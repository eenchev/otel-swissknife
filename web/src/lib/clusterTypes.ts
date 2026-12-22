// The cluster view of Main (docs/cluster.md): the instances from the status
// registry and the archive partitions.

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type ClusterSummary = Schemas["api.clusterSummary"];
/**
 * standby is true on a Main that waits for the leader to go away. With
 * leader election, each new leader has a higher leader_epoch.
 */
export type MainDetails = Schemas["cluster.MainDetails"] & {
  standby?: boolean;
  leader_epoch?: number;
};
export type Instance = Omit<Schemas["cluster.Instance"], "details"> & {
  details?: Omit<Schemas["cluster.Details"], "main"> & { main?: MainDetails };
};
export type InstancePage = Omit<Schemas["api.instancePage"], "instances"> & {
  instances: Instance[] | null;
};
export type Partition = Schemas["cluster.Partition"];
export type PartitionList = Schemas["api.partitionList"];
export type Backlog = Schemas["archive.Backlog"];
export type IngestorDetails = Schemas["cluster.IngestorDetails"];
export type AnalyzerDetails = Schemas["cluster.AnalyzerDetails"];
export type DesiredView = Schemas["api.desiredView"];
export type Desired = Schemas["cluster.Desired"];
export type Convergence = Schemas["cluster.Convergence"];
export type SettingsChange = Schemas["cluster.Change"];

/** The state of one instance in a preflight (docs/cluster.md#preflight). */
export interface PreflightMember {
  instance_id: string;
  boot_id: string;
  state: "ok" | "rejected" | "error" | "waiting" | "timed_out";
  error?: string;
  app_version?: string;
  fingerprint?: string;
}

/** A preflight of cluster-wide settings that blocked a publish. */
export interface Preflight {
  id: string;
  hash: string;
  passed: boolean;
  done: boolean;
  members: PreflightMember[];
  offline?: string[];
  disabled?: string[];
}
