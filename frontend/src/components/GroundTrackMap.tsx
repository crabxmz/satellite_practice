import { useMemo } from "react";
import DeckGL from "@deck.gl/react";
import { MapView, type PickingInfo } from "@deck.gl/core";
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
const MAP_VIEW = new MapView({ repeat: true });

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
}

type Pickable = { kind: "sat"; item: MapSatellite } | { kind: "station"; item: GroundStation };

// repeat: true wraps the world horizontally, so the map fills wide screens
// without empty space at the sides.
const INITIAL_VIEW = { longitude: 30, latitude: 0, zoom: 0.55, minZoom: 0.3, maxZoom: 6 };

export function GroundTrackMap({ satellites, tracks, stations, selectedId, onSelect, now }: Props) {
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
        getLineColor: [255, 255, 255],
        getLineWidth: (s) => (s.sat.noradId === selectedId ? 2 : 0),
        stroked: true,
        lineWidthUnits: "pixels",
        onClick: (info) => info.object && onSelect(info.object.sat.noradId),
        updateTriggers: { getRadius: [selectedId], getFillColor: [selectedId], getLineWidth: [selectedId] },
      }),
      new TextLayer<MapSatellite>({
        id: "satellite-labels",
        data: satellites,
        getPosition: (s) => [s.sat.position.lon, s.sat.position.lat],
        getText: (s) => s.sat.name,
        getSize: 12,
        getColor: (s) => [...s.color, dim(s.sat.noradId) ? 140 : 255] as [number, number, number, number],
        getPixelOffset: [0, -16],
        fontFamily: "Inter, system-ui, sans-serif",
        fontWeight: 600,
        updateTriggers: { getColor: [selectedId] },
      }),
    ];
  }, [satellites, tracks, stations, selectedId, onSelect, altKm, night]);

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
        text: `${picked.item.sat.name} (${picked.item.sat.noradId})\n${formatLat(p.lat)} ${formatLon(p.lon)}\nAlt ${p.altKm.toFixed(1)} km · ${p.speedKmS?.toFixed(2) ?? "–"} km/s`,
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
    <div className="map" data-testid="ground-track-map">
      <DeckGL
        views={MAP_VIEW}
        initialViewState={INITIAL_VIEW}
        controller={{ dragRotate: false }}
        layers={layers}
        getTooltip={getTooltip}
        getCursor={({ isHovering }) => (isHovering ? "pointer" : "grab")}
      />
      <div className="map-legend">
        <span><i className="legend-line" /> next 2.5 h</span>
        <span><i className="legend-line faded" /> last 45 min</span>
        <span><i className="legend-circle" /> station visibility ({altKm.toFixed(0)} km, ≥5°)</span>
        <span><i className="legend-night" /> night</span>
      </div>
    </div>
  );
}
