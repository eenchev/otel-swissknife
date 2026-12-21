// The cluster view of Main (docs/cluster.md): the instances from the status
// registry and the archive partitions.

import type { components } from "./api.gen";

type Schemas = components["schemas"];

export type ClusterSummary = Schemas["api.clusterSummary"];
export type Instance = Schemas["cluster.Instance"];
export type InstancePage = Schemas["api.instancePage"];
export type Partition = Schemas["cluster.Partition"];
export type PartitionList = Schemas["api.partitionList"];
export type Backlog = Schemas["archive.Backlog"];
export type IngestorDetails = Schemas["cluster.IngestorDetails"];
export type AnalyzerDetails = Schemas["cluster.AnalyzerDetails"];
export type MainDetails = Schemas["cluster.MainDetails"];
export type DesiredView = Schemas["api.desiredView"];
export type Desired = Schemas["cluster.Desired"];
export type Convergence = Schemas["cluster.Convergence"];
export type SettingsChange = Schemas["cluster.Change"];
