export interface HostMetrics {
  sampled_at: number
  cpu_percent: number
  cpu_count: number
  memory: { total_bytes: number; used_bytes: number; available_bytes: number; percent: number }
  disk_root: { total_bytes: number; used_bytes: number; free_bytes: number; percent: number }
  load_average: number[] | null
  uptime_seconds: number
}

export interface HostSample {
  sampled_at: number
  cpu_percent: number
  memory_percent: number
  disk_percent: number
}

export interface ServiceState {
  status: 'up' | 'down' | 'unknown' | 'degraded'
  container_status: string | null
  last_checked_at: number | null
  last_success_at: number | null
  consecutive_failures: number
  http_status: number | null
  latency_ms: number | null
  error: string | null
}

export interface MonitoredService {
  id: string
  name: string
  url: string
  interval_seconds: number
  failure_threshold: number
  expected_status: number
  container_name: string | null
  enabled: boolean
  state: ServiceState
}
