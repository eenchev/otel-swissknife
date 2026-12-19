// Types of the contract check (POST /api/v1/contracts/check).
import type { Signal } from "./types";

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
export interface ContractProblem extends ContractViolation {
  count: number;
}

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
