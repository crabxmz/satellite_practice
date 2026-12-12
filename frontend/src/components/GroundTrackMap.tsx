import { useEffect, useMemo, useRef, useState } from "react";
import DeckGL from "@deck.gl/react";
import { MapView, WebMercatorViewport, type PickingInfo } from "@deck.gl/core";
import { GeoJsonLayer, PathLayer, PolygonLayer, ScatterplotLayer, TextLayer } from "@deck.gl/layers";
import { feature } from "topojson-client";
import type { Topology, GeometryCollection } from "topojson-specification";
import type { FeatureCollection } from "geojson";
import landTopo from "world-atlas/land-110m.json";

import type { GroundStation, Satellite } from "../api/types";
import { graticule, nightPolygon, visibilityRadiusKm, type LonLat } from "../lib/geo";
import type { RGB } from "../lib/colors";
import { formatLat, formatLon } from "../lib/format";

const topo = landTopo as unknown as Topology<{ land: GeometryCollection }>;
const LAND = feature(topo, topo.objects.land) as unknown as FeatureCollection;
const GRATICULE = graticule(30);
// One copy of the world only. A repeated world draws every satellite and
// track twice whenever more than 360° of longitude fits on screen.
const MAP_VIEW = new MapView({ repeat: false });
const MAX_LAT = 85.05; // Web Mercator limit

export interface TrackSegments {
  past: LonLat[][];
  future: LonLat[][];
}

export interface MapSatellite {
  sat: Satellite;
  color: RGB;
}

interface Props {
  satellites: MapSatellite[];
  tracks: Map<number, TrackSegments>;
  stations: GroundStation[];
  selectedId: number | undefined;
  onSelect: (noradId: number) => void;
  now: Date;
  /** Time span actually drawn for the selected satellite, for an honest legend. */
  trackSpan?: { pastMin: number; futureMin: number };
  /** TLE age thresholds (hours): amber when older than warn, red when older than stale. */
  tleWarnHours?: number;
  tleStaleHours?: number;
}

type Pickable = { kind: "sat"; item: MapSatellite } | { kind: "station"; item: GroundStation };

interface ViewState {
  longitude: number;
  latitude: number;
  zoom: number;
}

/** Zoom at which the whole world exactly fills the map width. */
export const fitZoom = (width: number) => Math.log2(Math.max(width, 256) / 512);

const mercY = (lat: number) => Math.log(Math.tan(Math.PI / 4 + (lat * Math.PI) / 360));
// Inverse of mercY: radians → degrees is 180/π (a 360/π here once doubled the
// latitude on every pan or zoom until the map jumped past the pole).
const mercLat = (y: number) => (Math.atan(Math.sinh(y)) * 180) / Math.PI;

/**
 * Keeps the camera inside the single world: no zooming out past full width,
 * no panning past the antimeridian or beyond the Mercator poles.
 */
export function clampView(v: ViewState, width: number, height: number): ViewState {
  // deck.gl can propose a camera slightly past the poles (or NaN) while
  // zooming around the cursor. Sanitise first: Mercator maths on a latitude
  // beyond ±90° yields NaN, and an invalid latitude crashes the renderer.
  const finite = (x: number, d: number) => (Number.isFinite(x) ? x : d);
  const lat0 = Math.max(-MAX_LAT, Math.min(MAX_LAT, finite(v.latitude, 0)));
  const lon0 = ((((finite(v.longitude, 0) + 180) % 360) + 360) % 360) - 180;
  const zoom = Math.min(6, Math.max(fitZoom(width), finite(v.zoom, fitZoom(width))));
  const worldPx = 512 * 2 ** zoom;
  const halfLon = (width / 2 / worldPx) * 360;
  const longitude = halfLon >= 180 ? 0 : Math.min(180 - halfLon, Math.max(-180 + halfLon, lon0));
  const halfY = (height / 2 / worldPx) * 2 * Math.PI; // in Mercator radians
  const limit = mercY(MAX_LAT) - halfY;
  const latitude = limit <= 0 ? 0 : mercLat(Math.min(limit, Math.max(-limit, mercY(lat0))));
  return { longitude, latitude, zoom };
}

function useSize<E extends HTMLElement>() {
  const ref = useRef<E>(null);
  const [size, setSize] = useState({ width: 1000, height: 500 });
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) => e && e.contentRect.width > 0 && setSize({ width: e.contentRect.width, height: e.contentRect.height }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, size] as const;
}

const fmtSpan = (min: number) => (min >= 90 ? `${Math.floor(min / 60)} h ${String(Math.round(min % 60)).padStart(2, "0")} min` : `${Math.round(min)} min`);

export function GroundTrackMap({ satellites, tracks, stations, selectedId, onSelect, now, trackSpan, tleWarnHours = 24, tleStaleHours = 72 }: Props) {
  const [ref, size] = useSize<HTMLDivElement>();
  const [viewState, setViewState] = useState<ViewState>({ longitude: 0, latitude: 0, zoom: 0 });
  // Fit the world to the width on first layout and whenever the map resizes.
  useEffect(() => setViewState((v) => clampView(v, size.width, size.height)), [size.width, size.height]);
  const tleColor = (s: Satellite): [number, number, number] | undefined =>
    s.tleAgeHours > tleStaleHours ? [239, 68, 68] : s.tleAgeHours > tleWarnHours ? [251, 191, 36] : undefined;
  const selected = satellites.find((s) => s.sat.noradId === selectedId);
  const altKm = selected?.sat.position.altKm ?? 560;

  // Recompute the night shading once a minute, not on every clock tick.
  const minute = Math.floor(now.getTime() / 60_000);
  const night = useMemo(() => nightPolygon(new Date(minute * 60_000)), [minute]);

  const layers = useMemo(() => {
    const dim = (id: number) => selectedId !== undefined && id !== selectedId;

    const trackRows = satellites.flatMap(({ sat, color }) => {
      const t = tracks.get(sat.noradId);
      if (!t) return [];
      const faded = dim(sat.noradId);
      return [
        ...t.past.map((path) => ({ path, color: [...color, faded ? 30 : 90] as number[], width: 1.5 })),
        ...t.future.map((path) => ({ path, color: [...color, faded ? 55 : 230] as number[], width: faded ? 1.5 : 2.5 })),
      ];
    });

    return [
      new GeoJsonLayer({
        id: "land",
        data: LAND,
        filled: true,
        stroked: true,
        getFillColor: [48, 64, 84],
        getLineColor: [70, 88, 110],
        lineWidthMinPixels: 0.5,
      }),
      new PolygonLayer({
        id: "night",
        data: [{ polygon: night }],
        getPolygon: (d: { polygon: LonLat[] }) => d.polygon,
        getFillColor: [0, 0, 0, 125],
        stroked: false,
      }),
      new PathLayer({
        id: "graticule",
        data: GRATICULE,
        getPath: (d: LonLat[]) => d,
        getColor: [120, 140, 170, 35],
        widthUnits: "pixels",
        getWidth: 1,
      }),
      new ScatterplotLayer<GroundStation>({
        id: "station-visibility",
        data: stations,
        getPosition: (s) => [s.lon, s.lat],
        getRadius: (s) => visibilityRadiusKm(altKm, s.minElevationDeg) * 1000,
        radiusUnits: "meters",
        filled: true,
        stroked: true,
        getFillColor: [148, 163, 184, 18],
        getLineColor: [148, 163, 184, 110],
        lineWidthUnits: "pixels",
        getLineWidth: 1,
        updateTriggers: { getRadius: [altKm] },
      }),
      new PathLayer({
        id: "tracks",
        data: trackRows,
        getPath: (d: { path: LonLat[] }) => d.path,
        getColor: (d: { color: number[] }) => d.color as [number, number, number, number],
        getWidth: (d: { width: number }) => d.width,
        widthUnits: "pixels",
        jointRounded: true,
        capRounded: true,
      }),
      new ScatterplotLayer<GroundStation>({
        id: "stations",
        data: stations,
        pickable: true,
        getPosition: (s) => [s.lon, s.lat],
        getRadius: 4,
        radiusUnits: "pixels",
        getFillColor: [226, 232, 240],
        getLineColor: [15, 23, 42],
        stroked: true,
        lineWidthUnits: "pixels",
        getLineWidth: 1.5,
      }),
      new TextLayer<GroundStation>({
        id: "station-labels",
        data: stations,
        getPosition: (s) => [s.lon, s.lat],
        getText: (s) => s.name,
        getSize: 11,
        getColor: [203, 213, 225, 200],
        getPixelOffset: [0, 12],
        fontFamily: "Inter, system-ui, sans-serif",
      }),
      new ScatterplotLayer<MapSatellite>({
        id: "satellites",
        data: satellites,
        pickable: true,
        getPosition: (s) => [s.sat.position.lon, s.sat.position.lat],
        getRadius: (s) => (s.sat.noradId === selectedId ? 8 : 6),
        radiusUnits: "pixels",
        getFillColor: (s) => [...s.color, dim(s.sat.noradId) ? 120 : 255] as [number, number, number, number],
        // Selected: white ring. Aging/stale orbit data: amber/red ring.
        getLineColor: (s) => tleColor(s.sat) ?? [255, 255, 255],
        getLineWidth: (s) => (tleColor(s.sat) ? 2.5 : s.sat.noradId === selectedId ? 2 : 0),
        stroked: true,
        lineWidthUnits: "pixels",
        onClick: (info) => info.object && onSelect(info.object.sat.noradId),
        updateTriggers: { getRadius: [selectedId], getFillColor: [selectedId], getLineWidth: [selectedId, tleWarnHours, tleStaleHours], getLineColor: [tleWarnHours, tleStaleHours] },
      }),
      new TextLayer<MapSatellite>({
        id: "satellite-labels",
        data: satellites,
        getPosition: (s) => [s.sat.position.lon, s.sat.position.lat],
        getText: (s) => (tleColor(s.sat) ? `${s.sat.name} ⚠` : s.sat.name),
        getSize: 12,
        getColor: (s) => [...s.color, dim(s.sat.noradId) ? 140 : 255] as [number, number, number, number],
        getPixelOffset: [0, -16],
        fontFamily: "Inter, system-ui, sans-serif",
        fontWeight: 600,
        updateTriggers: { getColor: [selectedId] },
      }),
    ];
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [satellites, tracks, stations, selectedId, onSelect, altKm, night, tleWarnHours, tleStaleHours]);

  // Where is the selected satellite on screen? If it is outside the view
  // (often near the poles), point to it from the edge.
  const offscreen = useMemo(() => {
    if (!selected) return undefined;
    const vp = new WebMercatorViewport({ width: size.width, height: size.height, ...viewState });
    const lat = Math.max(-MAX_LAT, Math.min(MAX_LAT, selected.sat.position.lat));
    const [x, y] = vp.project([selected.sat.position.lon, lat]) as [number, number];
    const m = 8;
    if (x >= m && x <= size.width - m && y >= m && y <= size.height - m) return undefined;
    const angle = (Math.atan2(y - size.height / 2, x - size.width / 2) * 180) / Math.PI;
    // Keep clear of the legend along the bottom edge.
    return { x: Math.min(size.width - 90, Math.max(90, x)), y: Math.min(size.height - 56, Math.max(18, y)), angle };
  }, [selected, viewState, size]);

  const getTooltip = (info: PickingInfo) => {
    if (!info.object || !info.layer) return null;
    const picked: Pickable =
      info.layer.id === "satellites"
        ? { kind: "sat", item: info.object as MapSatellite }
        : { kind: "station", item: info.object as GroundStation };
    const style = { background: "#0f172a", color: "#e2e8f0", fontSize: "12px", border: "1px solid #334155", borderRadius: "6px" };
    if (picked.kind === "sat") {
      const p = picked.item.sat.position;
      return {
        text: `${picked.item.sat.name} (${picked.item.sat.noradId})\n${formatLat(p.lat)} ${formatLon(p.lon)}\nAlt ${p.altKm.toFixed(1)} km · ${p.speedKmS?.toFixed(2) ?? "–"} km/s\nTLE age ${picked.item.sat.tleAgeHours.toFixed(1)} h${tleColor(picked.item.sat) ? " ⚠" : ""}`,
        style,
      };
    }
    const s = picked.item;
    return {
      text: `${s.name} ground station\n${formatLat(s.lat)} ${formatLon(s.lon)}\nMask ${s.minElevationDeg}° · footprint ≈ ${Math.round(visibilityRadiusKm(altKm, s.minElevationDeg))} km`,
      style,
    };
  };

  return (
    <div className="map" data-testid="ground-track-map" ref={ref}>
      <DeckGL
        views={MAP_VIEW}
        viewState={viewState}
        onViewStateChange={({ viewState: v }) => setViewState(clampView(v as ViewState, size.width, size.height))}
        controller={{ dragRotate: false }}
        layers={layers}
        getTooltip={getTooltip}
        getCursor={({ isHovering }) => (isHovering ? "pointer" : "grab")}
      />
      {offscreen && selected && (
        <button
          type="button"
          className="offscreen"
          style={{ left: offscreen.x, top: offscreen.y }}
          onClick={() => setViewState((v) => clampView({ ...v, longitude: selected.sat.position.lon, latitude: selected.sat.position.lat }, size.width, size.height))}
          title="Selected satellite is outside the view: click to centre it"
        >
          <span className="arrow" style={{ transform: `rotate(${offscreen.angle}deg)` }}>➜</span> {selected.sat.name} {formatLat(selected.sat.position.lat)}
        </button>
      )}
      <div className="map-legend">
        {trackSpan && (
          <>
            <span><i className="legend-line" /> next {fmtSpan(trackSpan.futureMin)}</span>
            <span><i className="legend-line faded" /> last {fmtSpan(trackSpan.pastMin)}</span>
          </>
        )}
        <span><i className="legend-ring" /> TLE &gt; {tleWarnHours} h</span>
        <span><i className="legend-circle" /> station visibility ({altKm.toFixed(0)} km, ≥5°)</span>
        <span><i className="legend-night" /> night</span>
      </div>
    </div>
  );
}
