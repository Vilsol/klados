// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface Annotation {
  t: number;
  label: string;
  severity: string;
}

export interface MetricResult {
  name: string;
  unit: string;
  series: TimeSeries[] | null;
}

export interface MetricsCapability {
  hasMetricsServer: boolean;
  hasPrometheus: boolean;
  prometheusUrl?: string;
  hasKsm: boolean;
}

export interface MetricsResponse {
  source: string;
  metrics: MetricResult[] | null;
  thresholds: ThresholdLine[] | null;
  annotations: Annotation[] | null;
}

export interface ThresholdLine {
  label: string;
  series: TimeSeriesPoint[] | null;
}

export interface TimeSeries {
  labels: Record<string, string> | null;
  points: TimeSeriesPoint[] | null;
}

export interface TimeSeriesPoint {
  t: number;
  v: number;
}
