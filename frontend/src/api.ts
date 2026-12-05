import type { BackupDashboard, BackupRun, BackupServiceDetail, CheckSample, HostMetrics, HostSample, MonitoredService } from './types'

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const response = await fetch(`/api/v1${path}`, {
    credentials: 'same-origin',
    ...options,
    headers: { 'Content-Type': 'application/json', ...options.headers },
  })
  if (response.status === 204) return undefined as T
  const payload = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(payload.detail || `请求失败 (${response.status})`)
  return payload as T
}

export const api = {
  health: () => fetch('/health').then(async (response) => {
    if (!response.ok) throw new Error(`请求失败 (${response.status})`)
    return response.json() as Promise<{ version: string }>
  }),
  setup: () => request<{ setup_required: boolean }>('/auth/setup'),
  enroll: (init_token: string) => request<{ secret: string; otpauth_uri: string }>('/auth/enrollment', { method: 'POST', body: JSON.stringify({ init_token }) }),
  configureTotp: (init_token: string, code: string) => request('/auth/setup', { method: 'POST', body: JSON.stringify({ init_token, code }) }),
  login: (code: string) => request('/auth/login', { method: 'POST', body: JSON.stringify({ code }) }),
  logout: () => request<void>('/auth/logout', { method: 'POST' }),
  status: () => request<{ status: string }>('/status'),
  host: () => request<HostMetrics>('/host'),
  hostHistory: (hours: number) => request<{ samples: HostSample[] }>(`/host/history?hours=${hours}`),
  services: () => request<MonitoredService[]>('/services'),
  service: (id: string) => request<MonitoredService>(`/services/${id}`),
  serviceHistory: (id: string, hours = 24) => request<{ samples: CheckSample[] }>(`/services/${id}/history?hours=${hours}`),
  testNotification: () => request<{ status: string; message: string }>('/notifications/test', { method: 'POST' }),
  backups: () => request<BackupDashboard>('/backups'),
  backupService: (service: string) => request<BackupServiceDetail>(`/backups/${service}`),
  runBackup: (service: string) => request<BackupRun>(`/backups/${service}/run`, { method: 'POST' }),
  createService: (service: Pick<MonitoredService, 'name' | 'url' | 'interval_seconds' | 'failure_threshold' | 'expected_status' | 'container_name'>) => request('/services', { method: 'POST', body: JSON.stringify(service) }),
  checkService: (id: string) => request(`/services/${id}/check`, { method: 'POST' }),
  deleteService: (id: string) => request<void>(`/services/${id}`, { method: 'DELETE' }),
}
