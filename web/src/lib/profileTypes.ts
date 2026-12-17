// Shapes of the profiles API (internal/capture/profiles.go).

export interface FunctionStat {
  function: string;
  self: number;
  total: number;
}

export interface ProfileFunctions {
  capture: string;
  sample_type: string;
  sample_types: string[];
  profiles: number;
  functions: FunctionStat[];
}
