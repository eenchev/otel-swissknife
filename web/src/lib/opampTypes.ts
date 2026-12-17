// The agents (Collectors and SDKs) of the OpAMP server.

export interface OpAMPAttribute {
  key: string;
  value: string;
}

export interface OpAMPHealth {
  healthy: boolean;
  status: string;
  last_error?: string;
  start_time?: string;
  status_time?: string;
}

export interface OpAMPComponent extends OpAMPHealth {
  name: string;
}

export interface OpAMPConfigFile {
  name: string;
  content_type: string;
  body: string;
}

export interface OpAMPRemoteStatus {
  status: "unset" | "applying" | "applied" | "failed";
  error?: string;
  current: boolean;
}

export interface OpAMPAgent {
  id: string;
  name: string;
  version: string;
  host: string;
  os: string;
  identifying_attributes: OpAMPAttribute[];
  non_identifying_attributes: OpAMPAttribute[];
  capabilities: string[];
  accepts_remote_config: boolean;
  accepts_restart: boolean;
  transport: "websocket" | "http" | "";
  remote_address: string;
  connected: boolean;
  connected_at: string;
  last_seen: string;
  messages: number;
  health?: OpAMPHealth;
  components?: OpAMPComponent[];
  remote_config_status?: OpAMPRemoteStatus;
  restart_pending: boolean;
  effective_config?: OpAMPConfigFile[];
  remote_config?: string;
}

export interface OpAMPAgents {
  enabled: boolean;
  address?: string;
  agents: OpAMPAgent[];
}
