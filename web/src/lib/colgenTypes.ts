// Types of the Collector config generator API.
import type { Mark } from "../components/lintEditor";

export interface CollectorConfig {
  yaml: string;
  notes: string[];
  diagnostics: Mark[];
}
