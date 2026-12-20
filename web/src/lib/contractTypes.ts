// Types of the contract check (POST /api/v1/contracts/check).
import type { Signal } from "./types";

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type RuleStatus = "pass" | "fail" | "skip";

export interface ContractViolation {
  check: string;
  field?: string;
  detail: string;
  item?: string;
  service?: string;
  seq?: number;
  trace_id?: string;
  source?: string;
}

/** A distinct problem of a rule: its first violation and a count. */
export type ContractProblem = Schemas["contract.Problem"];

export interface ContractRule {
  name: string;
  description?: string;
  signal: Signal;
  severity: "error" | "warning";
  status: RuleStatus;
  checked: number;
  failed: number;
  violations: number;
  problems: ContractProblem[];
}

export interface ContractResult {
  contract: string;
  passed: boolean;
  items: number;
  errors: number;
  warnings: number;
  rules: ContractRule[];
}

/** The Weaver registry of the proxy (GET /api/v1/contracts/registry). */
export interface RegistryInfo {
  paths: string[];
  loaded: boolean;
  summary: {
    files: number;
    attributes: number;
    templates: number;
    metrics: number;
    events: number;
  };
}
