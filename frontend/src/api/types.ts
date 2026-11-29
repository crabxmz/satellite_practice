// Mirrors the JSON contract in backend/internal/interface/httpapi/dto.go.

export interface Position {
  time: string;
  lat: number;
  lon: number;
  altKm: number;
  speedKmS?: number;
}

export interface Satellite {
  noradId: number;
  name: string;
  epoch: string;
  tleAgeHours: number;
  inclinationDeg: number;
  periodMinutes: number;
  tle: { line1: string; line2: string };
  position: Position;
}

export interface GroundTrack {
  noradId: number;
  start: string;
  stepSeconds: number;
  points: Position[];
}

export interface GroundStation {
  id: string;
  name: string;
  lat: number;
  lon: number;
  altKm: number;
  minElevationDeg: number;
}

export interface Pass {
  satelliteId: number;
  satelliteName: string;
  stationId: string;
  stationName: string;
  aos: string;
  tca: string;
  los: string;
  durationSeconds: number;
  maxElevationDeg: number;
}

export interface PassesResponse {
  start: string;
  end: string;
  passes: Pass[];
}

export interface ApiErrorBody {
  error: { code: string; message: string };
}
