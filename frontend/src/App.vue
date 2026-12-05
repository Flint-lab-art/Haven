<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Activity, ArrowLeft, ChevronDown, CircleAlert, Clock3, Cpu, HardDrive, Layers3, LoaderCircle, LockKeyhole, LogOut, MemoryStick, Plus, RefreshCw, Server, ShieldCheck, Trash2, Gauge, ArrowUpRight, DatabaseBackup, KeyRound, Download } from 'lucide-vue-next'
import { api } from './api'
import type { BackupDashboard, BackupServiceDetail, CheckSample, HostMetrics, HostSample, MonitoredService } from './types'
import MetricChart from './components/MetricChart.vue'

const route = useRoute()
const router = useRouter()
const page = computed(() => String(route.name ?? 'overview'))
const hours = ref(24)
const host = ref<HostMetrics | null>(null)
const samples = ref<HostSample[]>([])
const services = ref<MonitoredService[]>([])
const detailService = ref<MonitoredService | null>(null)
const serviceSamples = ref<CheckSample[]>([])
const backups = ref<BackupDashboard | null>(null)
const backupServiceDetail = ref<BackupServiceDetail | null>(null)
const runningBackup = ref('')
const backupNotice = ref('')
const authenticated = ref(false)
const setupRequired = ref(false)
const busy = ref(false)
const refreshing = ref(false)
const testingNotification = ref(false)
const error = ref('')
const version = ref('读取中')
const initToken = ref('')
const enrollment = ref<{ secret: string; otpauth_uri: string } | null>(null)
const code = ref('')
const serviceForm = ref({ name: '', url: '', interval_seconds: 60, failure_threshold: 2, expected_status: 200, container_name: '' })
let refreshTimer: number | undefined

const upCount = computed(() => services.value.filter((service) => service.state.status === 'up').length)
const downCount = computed(() => services.value.filter((service) => service.state.status === 'down').length)
const unknownCount = computed(() => services.value.filter((service) => service.state.status === 'unknown').length)
const serviceAvailability = computed(() => services.value.length ? Math.round(upCount.value / services.value.length * 100) : null)
const overviewStatus = computed(() => {
  if (downCount.value) return '需要关注'
  if (unknownCount.value) return '检查中'
  if (!services.value.length) return '等待配置'
  return '运行正常'
})
const overviewStatusMessage = computed(() => {
  if (downCount.value) return `${downCount.value} 个服务当前未通过健康检查`
  if (unknownCount.value) return `${unknownCount.value} 个服务等待首次健康检查`
  if (!services.value.length) return '添加服务后即可查看可用性'
  return '主机与已配置服务均正常'
})
const latestIncidents = computed(() => services.value
  .filter((service) => service.state.status === 'down' || service.state.error)
  .sort((left, right) => (right.state.last_checked_at ?? 0) - (left.state.last_checked_at ?? 0))
  .slice(0, 5))
const uptime = computed(() => {
  const total = host.value?.uptime_seconds ?? 0
  const days = Math.floor(total / 86400)
  const hoursPart = Math.floor((total % 86400) / 3600)
  return days ? `${days} 天 ${hoursPart} 小时` : `${hoursPart} 小时`
})

async function loadHost() {
  const [live, history] = await Promise.all([api.host(), api.hostHistory(hours.value)])
  host.value = live
  samples.value = history.samples
}

async function loadServices() {
  services.value = await api.services()
}

async function loadBackups() {
  backups.value = await api.backups()
}

async function loadBackupService() {
  backupServiceDetail.value = await api.backupService(String(route.params.service ?? ''))
}

async function loadServiceDetail() {
  const id = String(route.params.id ?? '')
  detailService.value = null
  const [service, history] = await Promise.all([api.service(id), api.serviceHistory(id)])
  detailService.value = service
  serviceSamples.value = history.samples
}

async function loadDashboard() {
  error.value = ''
  refreshing.value = true
  try {
    const jobs = [loadServices()]
    if (page.value === 'host' || page.value === 'overview') jobs.push(loadHost())
    if (page.value === 'service-detail') jobs.push(loadServiceDetail())
    if (page.value === 'backups') jobs.push(loadBackups())
    if (page.value === 'backup-service') jobs.push(loadBackupService())
    await Promise.all(jobs)
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '读取监控数据失败'
  } finally {
    refreshing.value = false
  }
}

async function initialize() {
  busy.value = true
  error.value = ''
  try {
    enrollment.value = await api.enroll(initToken.value)
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法生成绑定密钥'
  } finally {
    busy.value = false
  }
}

async function confirmSetup() {
  busy.value = true
  error.value = ''
  try {
    await api.configureTotp(initToken.value, code.value)
    setupRequired.value = false
    enrollment.value = null
    code.value = ''
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '绑定失败'
  } finally {
    busy.value = false
  }
}

async function signIn() {
  busy.value = true
  error.value = ''
  try {
    await api.login(code.value)
    authenticated.value = true
    code.value = ''
    if (route.name === 'login') {
      const redirect = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/') ? route.query.redirect : '/'
      await router.replace(redirect)
    }
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '验证码无效'
  } finally {
    busy.value = false
  }
}

async function signOut() {
  await api.logout()
  authenticated.value = false
  await router.replace('/')
}

async function createService() {
  busy.value = true
  error.value = ''
  try {
    await api.createService({ ...serviceForm.value, container_name: serviceForm.value.container_name || null })
    serviceForm.value = { name: '', url: '', interval_seconds: 60, failure_threshold: 2, expected_status: 200, container_name: '' }
    await loadServices()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '添加服务失败'
  } finally {
    busy.value = false
  }
}

async function checkService(service: MonitoredService) {
  busy.value = true
  try {
    await api.checkService(service.id)
    await Promise.all([loadServices(), page.value === 'service-detail' ? loadServiceDetail() : Promise.resolve()])
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '检查失败'
  } finally {
    busy.value = false
  }
}

async function testNotification() {
  testingNotification.value = true
  error.value = ''
  try {
    const result = await api.testNotification()
    error.value = result.message || 'Bark 测试通知已发送'
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '发送 Bark 测试通知失败'
  } finally {
    testingNotification.value = false
  }
}

async function runBackup(serviceID: string) {
  runningBackup.value = serviceID
  error.value = ''
  try {
    await api.runBackup(serviceID)
    backupNotice.value = '备份完成，归档已写入本地目录'
    await loadBackups()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '备份失败'
    await loadBackups().catch(() => undefined)
  } finally {
    runningBackup.value = ''
  }
}

const backupSuccessCount = computed(() => backups.value?.runs.filter((run) => run.status === 'succeeded').length ?? 0)
const backupFailureCount = computed(() => backups.value?.runs.filter((run) => run.status === 'failed' || run.cos_status === 'failed').length ?? 0)
const latestBackupRun = computed(() => backups.value?.runs.find((run) => run.status === 'succeeded') ?? null)
const backupTotalBytes = computed(() => backups.value?.runs.reduce((total, run) => total + (run.size_bytes ?? 0), 0) ?? 0)
const latestCOSRun = computed(() => backups.value?.runs.find((run) => run.cos_status === 'succeeded' || run.cos_status === 'failed') ?? null)
const cosSummaryStatus = computed(() => !backups.value?.cos_enabled ? 'neutral' : latestCOSRun.value?.cos_status === 'succeeded' ? 'cloud' : latestCOSRun.value?.cos_status === 'failed' ? 'warning' : 'neutral')
const cosSummaryLabel = computed(() => !backups.value?.cos_enabled ? '未启用' : latestCOSRun.value?.cos_status === 'succeeded' ? '已校验' : latestCOSRun.value?.cos_status === 'failed' ? '上传失败' : '待上传')
function cosStatusLabel(status?: string) {
  return ({ succeeded: 'COS 已上传并校验', failed: 'COS 上传或校验失败', disabled: '未启用 COS', unknown: '旧记录，状态未知' } as Record<string, string>)[status ?? ''] ?? '等待结果'
}
async function removeService(service: MonitoredService) {
  if (!window.confirm(`删除监控目标“${service.name}”？`)) return
  try {
    await api.deleteService(service.id)
    await loadServices()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '删除失败'
  }
}

function formatBytes(value: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let size = value
  let unit = 0
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++ }
  return `${size.toFixed(unit > 1 ? 1 : 0)} ${units[unit]}`
}

function formatTime(value: number | null) {
  return value ? new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', month: 'short', day: 'numeric' }).format(value * 1000) : '尚未检查'
}

function statusLabel(status: string) {
  return ({ up: '正常', down: '异常', unknown: '等待检查', degraded: '降级' } as Record<string, string>)[status] ?? status
}

function serviceChartPoints(samples: CheckSample[]) {
  if (samples.length < 2) return ''
  const maxLatency = Math.max(...samples.map((sample) => sample.latency_ms ?? 0), 1)
  const lastIndex = samples.length - 1
  return samples.map((sample, index) => {
    const x = 8 + index / lastIndex * 584
    const y = 132 - (sample.latency_ms ?? 0) / maxLatency * 112
    return `${x},${y}`
  }).join(' ')
}

watch(() => [authenticated.value, route.name, route.params.id] as const, ([isAuthenticated, routeName, serviceID]) => {
  if (!isAuthenticated) return
  if (routeName === 'service-detail' && serviceID) {
    void loadServiceDetail().catch((cause) => { error.value = cause instanceof Error ? cause.message : '无法读取服务详情' })
  }
}, { immediate: true })

watch(() => [route.name, route.params.service] as const, ([routeName, serviceID], [previousRouteName, previousServiceID]) => {
	if (authenticated.value && routeName && routeName !== 'login' && routeName !== 'service-detail' && (routeName !== previousRouteName || serviceID !== previousServiceID)) {
    void loadDashboard()
  }
})

onMounted(async () => {
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = '未知'
  }
  try {
    const state = await api.setup()
    setupRequired.value = state.setup_required
    if (!state.setup_required) {
      try {
        await api.status()
        authenticated.value = true
        if (route.name === 'login') await router.replace('/')
        else await loadDashboard()
      } catch {
        authenticated.value = false
        if (route.name !== 'login') await router.replace({ name: 'login', query: { redirect: route.fullPath } })
      }
    } else if (route.name !== 'login') {
      await router.replace({ name: 'login', query: { redirect: route.fullPath } })
    }
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '连接 Haven 失败'
  }
  refreshTimer = window.setInterval(() => {
    if (authenticated.value) void loadDashboard()
  }, 15000)
})

onUnmounted(() => window.clearInterval(refreshTimer))
</script>

<template>
  <main v-if="setupRequired || !authenticated" class="auth-shell">
    <section class="auth-panel">
      <div class="brand-mark"><Activity :size="20" /></div>
      <p class="eyebrow">PERSONAL INFRASTRUCTURE</p>
      <h1>{{ setupRequired ? '连接你的认证器' : '欢迎回来' }}</h1>
      <p class="auth-copy">{{ setupRequired ? '使用一次性初始化令牌绑定 TOTP，之后通过动态验证码访问控制台。' : '输入认证器当前显示的 6 位动态验证码。' }}</p>
      <template v-if="setupRequired">
        <label class="field-label" for="init-token">初始化令牌</label>
        <input id="init-token" v-model="initToken" autocomplete="off" type="password" placeholder="粘贴初始化令牌" />
        <button class="button button-primary full-button" :disabled="busy || !initToken" @click="initialize"><LoaderCircle v-if="busy" class="spin" :size="16" />生成绑定密钥</button>
        <div v-if="enrollment" class="enrollment-box">
          <span class="field-label">认证器密钥</span><code>{{ enrollment.secret }}</code>
          <a :href="enrollment.otpauth_uri">在认证器中打开</a>
          <label class="field-label" for="setup-code">输入当前验证码完成绑定</label>
          <input id="setup-code" v-model="code" inputmode="numeric" maxlength="6" autocomplete="one-time-code" placeholder="000000" />
          <button class="button button-primary full-button" :disabled="busy || code.length !== 6" @click="confirmSetup">确认绑定</button>
        </div>
      </template>
      <template v-else>
        <label class="field-label" for="totp-code">动态验证码</label>
        <input id="totp-code" v-model="code" class="code-input" inputmode="numeric" maxlength="6" autocomplete="one-time-code" placeholder="000000" @keyup.enter="signIn" />
        <button class="button button-primary full-button" :disabled="busy || code.length !== 6" @click="signIn"><LockKeyhole :size="16" />安全登录</button>
      </template>
      <p v-if="error" class="error-banner"><CircleAlert :size="16" />{{ error }}</p>
    </section>
    <span class="auth-footnote"><ShieldCheck :size="14" />本地认证 · 安全会话</span>
    <div class="auth-records" aria-label="备案信息">
      <a href="https://beian.mps.gov.cn/#/query/webSearch?code=32039102000739" target="_blank" rel="noreferrer"><img src="/gongan.png" alt="公安备案图标" />苏公网安备32039102000739号</a>
      <a href="https://beian.miit.gov.cn/" target="_blank" rel="noreferrer">苏ICP备2026082406号-1</a>
    </div>
  </main>

  <div v-else class="app-shell">
    <aside class="sidebar">
      <div class="brand"><span class="brand-mark"><Activity :size="20" /></span><span>haven<span class="brand-period">.</span></span></div>
      <div class="side-label">监控</div>
      <nav class="side-nav" aria-label="主导航">
        <RouterLink to="/" custom v-slot="{ navigate, isActive }"><button :class="['nav-item', { active: isActive && page === 'overview' }]" @click="navigate"><Gauge :size="17" /><span>总览</span><span v-if="isActive && page === 'overview'" class="nav-indicator"></span></button></RouterLink>
        <RouterLink to="/host" custom v-slot="{ navigate, isActive }"><button :class="['nav-item', { active: isActive }]" @click="navigate"><Server :size="17" /><span>主机资源</span><span v-if="isActive" class="nav-indicator"></span></button></RouterLink>
        <RouterLink to="/services" custom v-slot="{ navigate, isActive }"><button :class="['nav-item', { active: isActive }]" @click="navigate"><Layers3 :size="17" /><span>服务监控</span><span v-if="downCount" class="nav-count">{{ downCount }}</span></button></RouterLink>
        <RouterLink to="/backups" custom v-slot="{ navigate, isActive }"><button :class="['nav-item', { active: isActive }]" @click="navigate"><DatabaseBackup :size="17" /><span>备份管理</span><span v-if="isActive" class="nav-indicator"></span></button></RouterLink>
      </nav>
      <div class="sidebar-spacer"></div>
      <div class="version-label">版本 {{ version }}</div>
      <div class="host-mini"><span class="online-dot"></span><span>本机运行中</span><ChevronDown :size="14" /></div>
      <button class="profile-button" @click="signOut"><span class="avatar">H</span><span class="profile-name">管理员<small>个人实例</small></span><LogOut :size="16" /></button>
    </aside>

    <div class="main-column">
      <header class="topbar">
        <div class="breadcrumbs"><span>控制台</span><span class="crumb-slash">/</span><strong>{{ page === 'overview' ? '总览' : page === 'host' ? '主机资源' : page === 'service-detail' ? '服务详情' : page === 'backups' || page === 'backup-service' ? '备份管理' : '服务监控' }}</strong></div>
        <div class="top-actions"><span class="secure-badge"><ShieldCheck :size="14" />安全连接</span><button class="icon-button" title="刷新数据" aria-label="刷新数据" :disabled="refreshing" @click="loadDashboard"><RefreshCw :size="17" :class="{ spin: refreshing }" /></button></div>
      </header>

      <div class="content-wrap">
        <div v-if="error" class="error-banner page-error"><CircleAlert :size="17" />{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>

        <template v-if="page === 'overview'">
          <div class="page-heading"><div><p class="eyebrow">SYSTEM OVERVIEW</p><h1>运行总览</h1><p class="heading-copy">主机状态、服务可用性与近期异常</p></div><span class="overview-time"><span class="online-dot"></span>实时数据 · 15 秒刷新</span></div>
          <section class="overview-grid">
            <article class="overview-health"><div class="overview-health-top"><span class="resource-icon cpu-icon"><Activity :size="18" /></span><span :class="['health-state', { warning: downCount > 0, pending: unknownCount > 0 && !downCount }]">{{ overviewStatus }}</span></div><div class="overview-health-main"><strong>{{ downCount ? '部分服务异常' : unknownCount ? '健康检查进行中' : services.length ? '系统运行良好' : '等待添加服务' }}</strong><span>{{ overviewStatusMessage }}</span></div><div class="overview-health-bottom"><span>{{ formatTime(host?.sampled_at ?? null) }} 更新</span><RouterLink to="/host">主机详情 <ArrowUpRight :size="14" /></RouterLink></div></article>
            <article class="overview-stat"><span class="overview-stat-label">服务可用率</span><strong>{{ serviceAvailability ?? '—' }}<small v-if="serviceAvailability !== null">%</small></strong><span class="overview-stat-foot">{{ services.length ? `${upCount} / ${services.length} 个服务正常` : '暂无监控目标' }}</span><div class="mini-bar"><span :style="{ width: `${serviceAvailability ?? 0}%` }"></span></div></article>
            <article class="overview-stat"><span class="overview-stat-label">主机 CPU</span><strong>{{ host ? host.cpu_percent.toFixed(1) : '--' }}<small>%</small></strong><span class="overview-stat-foot">{{ host?.cpu_count ?? '--' }} 个逻辑核心</span><div class="mini-bar"><span :style="{ width: `${host?.cpu_percent ?? 0}%` }"></span></div></article>
            <article class="overview-stat"><span class="overview-stat-label">内存占用</span><strong>{{ host ? host.memory.percent.toFixed(1) : '--' }}<small>%</small></strong><span class="overview-stat-foot">{{ host ? `${formatBytes(host.memory.used_bytes)} / ${formatBytes(host.memory.total_bytes)}` : '读取中' }}</span><div class="mini-bar memory-bar"><span :style="{ width: `${host?.memory.percent ?? 0}%` }"></span></div></article>
          </section>
          <section class="overview-columns"><div class="overview-panel"><div class="section-heading"><div><h2>监控服务</h2><p>{{ services.length }} 个已配置目标</p></div><RouterLink class="overview-link" to="/services">查看全部 <ArrowUpRight :size="14" /></RouterLink></div><div v-if="!services.length" class="overview-empty">还没有监控目标 <RouterLink to="/services">添加服务</RouterLink></div><div v-else class="overview-service-list"><RouterLink v-for="service in services.slice(0, 5)" :key="service.id" :to="`/services/${service.id}`" class="overview-service-row"><span :class="['overview-service-icon', `status-${service.state.status}`]"><Server :size="15" /></span><span class="overview-service-main"><strong>{{ service.name }}</strong><small>{{ service.url }}</small></span><span :class="['status-pill', `status-${service.state.status}`]"><i></i>{{ statusLabel(service.state.status) }}</span><span class="overview-latency">{{ service.state.latency_ms == null ? '—' : `${service.state.latency_ms} ms` }}</span><ArrowUpRight :size="14" class="overview-row-arrow" /></RouterLink></div></div>
            <div class="overview-panel"><div class="section-heading"><div><h2>近期异常</h2><p>最近检查失败的服务</p></div><CircleAlert :size="16" class="incident-icon" /></div><div v-if="!latestIncidents.length" class="incident-empty"><span class="incident-check"><ShieldCheck :size="17" /></span><strong>暂无待处理异常</strong><small>服务检查异常后会显示在这里</small></div><RouterLink v-for="service in latestIncidents" :key="service.id" :to="`/services/${service.id}`" class="incident-row"><span class="incident-mark"><CircleAlert :size="15" /></span><span><strong>{{ service.name }}</strong><small>{{ service.state.error || '服务检查失败' }}</small></span><time>{{ formatTime(service.state.last_checked_at) }}</time></RouterLink></div></section>
        </template>

        <template v-else-if="page === 'host'">
          <div class="page-heading"><div><p class="eyebrow">HOST OVERVIEW</p><h1>主机资源</h1><p class="heading-copy">服务器运行状态与资源使用情况</p></div><label class="range-select"><Clock3 :size="15" /><select v-model.number="hours" @change="loadHost"><option :value="1">最近 1 小时</option><option :value="6">最近 6 小时</option><option :value="24">最近 24 小时</option></select><ChevronDown :size="14" /></label></div>
          <section class="resource-grid">
            <article class="resource-card cpu-card"><div class="card-top"><span class="resource-icon cpu-icon"><Cpu :size="17" /></span><span class="live-label"><span class="online-dot"></span>实时</span></div><div class="resource-value">{{ host ? `${host.cpu_percent.toFixed(1)}%` : '--' }}</div><div class="resource-label">CPU 使用率</div><div class="resource-foot">{{ host?.cpu_count ?? '--' }} 个逻辑核心</div><div class="mini-bar"><span :style="{ width: `${host?.cpu_percent ?? 0}%` }"></span></div></article>
            <article class="resource-card memory-card"><div class="card-top"><span class="resource-icon memory-icon"><MemoryStick :size="17" /></span><span class="live-label"><span class="online-dot"></span>实时</span></div><div class="resource-value">{{ host ? `${host.memory.percent.toFixed(1)}%` : '--' }}</div><div class="resource-label">内存使用率</div><div class="resource-foot">{{ host ? `${formatBytes(host.memory.used_bytes)} / ${formatBytes(host.memory.total_bytes)}` : '读取中' }}</div><div class="mini-bar memory-bar"><span :style="{ width: `${host?.memory.percent ?? 0}%` }"></span></div></article>
            <article class="resource-card disk-card"><div class="card-top"><span class="resource-icon disk-icon"><HardDrive :size="17" /></span><span class="live-label"><span class="online-dot"></span>实时</span></div><div class="resource-value">{{ host ? `${host.disk_root.percent.toFixed(1)}%` : '--' }}</div><div class="resource-label">根分区使用率</div><div class="resource-foot">{{ host ? `${formatBytes(host.disk_root.used_bytes)} / ${formatBytes(host.disk_root.total_bytes)}` : '读取中' }}</div><div class="mini-bar disk-bar"><span :style="{ width: `${host?.disk_root.percent ?? 0}%` }"></span></div></article>
            <article class="resource-card load-card"><div class="card-top"><span class="resource-icon load-icon"><Activity :size="17" /></span><span class="load-caption">1 分钟平均</span></div><div class="resource-value">{{ host?.load_average?.[0].toFixed(2) ?? '--' }}</div><div class="resource-label">系统负载</div><div class="resource-foot">运行时间 {{ uptime }}</div><div class="load-scale"><span>0</span><span>{{ host?.cpu_count ?? 1 }} cores</span></div></article>
          </section>

          <section class="chart-section"><div class="section-heading"><div><h2>资源趋势</h2><p>每分钟采样 · 保留 30 天</p></div><span class="sample-count">{{ samples.length }} 个采样点</span></div><div class="chart-grid"><MetricChart title="CPU 使用率" :samples="samples" field="cpu_percent" color="#14877a" /><MetricChart title="内存使用率" :samples="samples" field="memory_percent" color="#4778b7" /><MetricChart title="磁盘使用率" :samples="samples" field="disk_percent" color="#cf8142" /></div></section>
          <section class="host-details"><div><span class="detail-label">主机状态</span><strong><span class="online-dot"></span>运行正常</strong></div><div><span class="detail-label">最近更新</span><strong>{{ host ? formatTime(host.sampled_at) : '读取中' }}</strong></div><div><span class="detail-label">系统负载</span><strong>{{ host?.load_average?.map((value) => value.toFixed(2)).join(' / ') ?? '不可用' }}</strong></div></section>
        </template>

        <template v-else-if="page === 'services'">
          <div class="page-heading"><div><p class="eyebrow">SERVICE HEALTH</p><h1>服务监控</h1><p class="heading-copy">HTTP 探活与 Docker 容器状态</p></div><div class="service-summary"><span><i class="summary-dot good"></i>{{ upCount }} 正常</span><span><i class="summary-dot bad"></i>{{ downCount }} 异常</span><button class="button button-quiet notification-test" :disabled="testingNotification" @click="testNotification"><LoaderCircle v-if="testingNotification" class="spin" :size="14" /><Activity v-else :size="14" />{{ testingNotification ? '发送中' : '测试通知' }}</button></div></div>
          <section class="add-service"><div class="section-heading"><div><h2>添加监控目标</h2><p>配置服务地址，可选关联本机 Docker 容器</p></div><span class="form-marker"><Plus :size="15" />新目标</span></div><form class="service-form" @submit.prevent="createService"><label>服务名称<input v-model.trim="serviceForm.name" required maxlength="120" placeholder="例如：Home Assistant" /></label><label class="url-field">健康检查地址<input v-model.trim="serviceForm.url" required type="url" placeholder="http://127.0.0.1:8123/health" /></label><label>容器名称 <span class="optional">可选</span><input v-model.trim="serviceForm.container_name" maxlength="128" placeholder="home-assistant" /></label><label>检查间隔<input v-model.number="serviceForm.interval_seconds" type="number" min="30" max="86400" required /><small>秒</small></label><label>失败阈值<input v-model.number="serviceForm.failure_threshold" type="number" min="1" max="10" required /><small>次</small></label><label>预期状态码<input v-model.number="serviceForm.expected_status" type="number" min="100" max="599" required /></label><button class="button button-primary add-button" type="submit" :disabled="busy"><Plus :size="16" />添加服务</button></form></section>
          <section class="service-list"><div class="section-heading"><div><h2>监控目标</h2><p>{{ services.length }} 个已配置服务 · 每 15 秒刷新</p></div><button class="button button-quiet" :disabled="refreshing" @click="loadServices"><RefreshCw :size="15" :class="{ spin: refreshing }" />刷新</button></div>
            <div v-if="!services.length" class="empty-state"><div class="empty-icon"><Layers3 :size="22" /></div><h3>还没有监控目标</h3><p>添加第一个服务地址，开始检查 HTTP 可用性。</p></div>
            <div v-else class="table-wrap"><table><thead><tr><th>服务</th><th>状态</th><th>容器</th><th>响应</th><th>最近检查</th><th>间隔</th><th aria-label="操作"></th></tr></thead><tbody><tr v-for="service in services" :key="service.id"><td><RouterLink class="service-name service-name-link" :to="`/services/${service.id}`"><span class="service-symbol"><Server :size="16" /></span><span><strong>{{ service.name }}</strong><small>{{ service.url }}</small></span><ArrowUpRight :size="13" class="service-link-icon" /></RouterLink></td><td><span :class="['status-pill', `status-${service.state.status}`]"><i></i>{{ statusLabel(service.state.status) }}</span><small v-if="service.state.error" class="row-error">{{ service.state.error }}</small></td><td><span v-if="service.container_name" class="container-label"><span :class="['container-dot', { healthy: service.state.container_status === 'running' }]" />{{ service.container_name }}</span><span v-else class="muted-text">未关联</span></td><td><span class="latency">{{ service.state.latency_ms == null ? '—' : `${service.state.latency_ms} ms` }}</span><small v-if="service.state.http_status" class="http-code">HTTP {{ service.state.http_status }}</small></td><td>{{ formatTime(service.state.last_checked_at) }}</td><td>每 {{ service.interval_seconds }} 秒</td><td><div class="row-actions"><button class="icon-button small" title="立即检查" aria-label="立即检查" :disabled="busy" @click="checkService(service)"><RefreshCw :size="15" /></button><button class="icon-button small delete-button" title="删除目标" aria-label="删除目标" @click="removeService(service)"><Trash2 :size="15" /></button></div></td></tr></tbody></table></div>
          </section>
        </template>

        <template v-else-if="page === 'backups' && backups">
          <div class="page-heading"><div><p class="eyebrow">SERVICE BACKUPS</p><h1>备份管理</h1><p class="heading-copy">本地快照、加密归档与异地存储</p></div><span class="overview-time"><span :class="['backup-key-dot', { ready: backups.recipient_configured }]" />{{ backups.recipient_configured ? 'age 加密已配置' : '等待配置加密密钥' }}</span></div>
          <div v-if="backupNotice" class="backup-notice"><ShieldCheck :size="15" />{{ backupNotice }}<button class="text-button" @click="backupNotice = ''">关闭</button></div>
          <section class="backup-summary-grid"><article class="backup-summary-card"><span class="backup-summary-icon local"><DatabaseBackup :size="17" /></span><span class="backup-summary-label">本地归档</span><strong>{{ backupSuccessCount }}</strong><small>最近 {{ latestBackupRun ? formatTime(latestBackupRun.started_at) : '尚未执行' }}</small></article><article class="backup-summary-card"><span class="backup-summary-icon secure"><KeyRound :size="17" /></span><span class="backup-summary-label">本地加密</span><strong>{{ backups.recipient_configured ? '已启用' : '未配置' }}</strong><small>age 公钥 · 私钥离线</small></article><article class="backup-summary-card"><span :class="['backup-summary-icon', cosSummaryStatus]"><ArrowUpRight :size="17" /></span><span class="backup-summary-label">COS 异地副本</span><strong>{{ cosSummaryLabel }}</strong><small>{{ latestCOSRun ? formatTime(latestCOSRun.started_at) : '等待首次上传' }}</small></article><article class="backup-summary-card"><span class="backup-summary-icon warning"><CircleAlert :size="17" /></span><span class="backup-summary-label">备份失败</span><strong>{{ backupFailureCount }}</strong><small>{{ formatBytes(backupTotalBytes) }} 本地保留</small></article></section>
          <section class="backup-security"><div class="backup-security-icon"><KeyRound :size="18" /></div><div class="backup-security-copy"><h2>恢复向导</h2><p>归档使用 age 公钥加密。下载后在持有离线私钥的可信设备解密，再确认内容并解压到隔离目录。私钥不会上传至 Haven 或 COS。</p></div><details class="restore-guide"><summary>查看恢复命令</summary><ol><li>将归档和私钥文件放在可信设备同一目录。</li><li>可对照版本详情中的 SHA-256：<code>sha256sum ARCHIVE.tar.gz.age</code></li><li>解密并验证 age 认证完整性：<code>age -d -i haven-backup-key.txt -o restore.tar.gz ARCHIVE.tar.gz.age</code></li><li>先查看文件清单：<code>tar -tzf restore.tar.gz</code></li><li>确认后解压到临时目录：<code>mkdir -p restore && tar -xzf restore.tar.gz -C restore</code></li><li>停止对应服务，再按归档内的 data、Compose 和配置文件执行恢复。</li></ol></details><div v-if="backups.recipient_configured" class="backup-recipient"><span>当前加密接收方</span><code>{{ backups.recipient }}</code></div><div v-else class="backup-setup-note"><span>在可信设备生成并离线保存私钥后，在服务器配置公钥：</span><code>sudo tee /etc/haven/backup-recipient</code><small>粘贴 age 公钥后按 Ctrl+D 保存</small></div><small class="backup-private-warning"><CircleAlert :size="14" />离线保存私钥；持有私钥即可解开归档中的服务密钥和数据。</small></section>
          <section class="backup-targets"><div class="section-heading"><div><h2>备份目标</h2><p>归档目录 {{ backups.backup_root }}/&lt;服务名&gt;/ · 备份期间只暂停对应服务</p></div><span class="backup-encryption-label"><KeyRound :size="13" />压缩并加密</span></div><div class="backup-target-list"><article v-for="target in backups.targets" :key="target.id" class="backup-target-row"><span class="backup-target-icon"><DatabaseBackup :size="17" /></span><div class="backup-target-main"><RouterLink class="backup-target-title" :to="`/backups/${target.id}`">{{ target.name }}<ArrowUpRight :size="13" /></RouterLink><small>{{ target.frequency }}<span>·</span>{{ target.last_at ? `上次 ${formatTime(target.last_at)}` : '尚未备份' }}</small></div><span class="backup-target-result" :class="{ failed: target.last_status === 'failed', ready: target.last_status === 'succeeded' }">{{ target.last_status === 'failed' ? '失败' : target.last_status === 'succeeded' ? `${formatBytes(target.last_size_bytes ?? 0)} · 完成` : '等待执行' }}</span><button class="button button-quiet backup-run-button" :disabled="!backups.recipient_configured || runningBackup !== ''" @click="runBackup(target.id)"><LoaderCircle v-if="runningBackup === target.id" class="spin" :size="14" /><RefreshCw v-else :size="14" />{{ runningBackup === target.id ? '备份中' : '立即备份' }}</button></article></div></section>
          <section class="service-list backup-history"><div class="section-heading"><div><h2>执行记录</h2><p>最近 30 次手动和定时备份</p></div><button class="icon-button" title="刷新记录" aria-label="刷新记录" @click="loadBackups"><RefreshCw :size="16" /></button></div><div v-if="!backups.runs.length" class="empty-state"><div class="empty-icon"><DatabaseBackup :size="22" /></div><h3>还没有备份记录</h3><p>配置公钥后，可以从上方手动触发首次备份。</p></div><div v-else class="table-wrap"><table><thead><tr><th>服务</th><th>触发方式</th><th>结果</th><th>归档大小</th><th>开始时间</th><th>归档</th><th aria-label="下载"></th></tr></thead><tbody><tr v-for="run in backups.runs" :key="run.id"><td>{{ backups.targets.find((target) => target.id === run.service_id)?.name ?? run.service_id }}</td><td>{{ run.trigger === 'scheduled' ? '定时' : '手动' }}</td><td><span :class="['status-pill', run.status === 'succeeded' ? 'status-up' : run.status === 'failed' ? 'status-down' : 'status-unknown']"><i></i>{{ run.status === 'succeeded' ? '成功' : run.status === 'failed' ? '失败' : '执行中' }}</span><small v-if="run.error" class="row-error">{{ run.error }}</small></td><td>{{ run.size_bytes == null ? '—' : formatBytes(run.size_bytes) }}</td><td>{{ formatTime(run.started_at) }}</td><td><code class="backup-archive-name">{{ run.archive || '—' }}</code></td><td><a v-if="run.status === 'succeeded'" class="icon-button small backup-download" :href="`/api/v1/backups/runs/${run.id}/download`" :title="`下载 ${run.archive}`" :aria-label="`下载 ${run.archive}`"><Download :size="15" /></a></td></tr></tbody></table></div></section>
        </template>

        <template v-else-if="page === 'backups'">
          <div class="empty-state detail-loading"><LoaderCircle class="spin" :size="22" /><span>读取备份状态中</span></div>
        </template>

        <template v-else-if="page === 'backup-service' && backupServiceDetail">
          <div class="page-heading detail-heading"><div><RouterLink class="back-link" to="/backups"><ArrowLeft :size="14" />备份管理</RouterLink><p class="eyebrow">BACKUP HISTORY</p><h1>{{ backupServiceDetail.target.name }}</h1><p class="heading-copy">{{ backupServiceDetail.backup_root }}/{{ backupServiceDetail.target.id }}/ · {{ backupServiceDetail.target.frequency }}</p></div><button class="button button-primary" :disabled="!backupServiceDetail.recipient_configured || runningBackup !== ''" @click="runBackup(backupServiceDetail.target.id)"><LoaderCircle v-if="runningBackup === backupServiceDetail.target.id" class="spin" :size="14" /><RefreshCw v-else :size="14" />{{ runningBackup === backupServiceDetail.target.id ? '备份中' : '立即备份' }}</button></div>
          <section class="backup-timeline-section"><div class="section-heading"><div><h2>备份版本</h2><p>{{ backupServiceDetail.runs.filter((run) => run.status === 'succeeded').length }} 个本地归档 · 过期版本按保留策略清理</p></div><button class="icon-button" title="刷新记录" aria-label="刷新记录" @click="loadBackupService"><RefreshCw :size="16" /></button></div><div v-if="!backupServiceDetail.runs.length" class="empty-state"><div class="empty-icon"><DatabaseBackup :size="22" /></div><h3>当前没有保留的备份</h3><p>该服务的记录会保留在此处；已过期的归档按策略删除。</p></div><div v-else class="backup-timeline"><article v-for="run in backupServiceDetail.runs" :key="run.id" class="backup-version"><span :class="['backup-version-mark', run.status === 'succeeded' ? 'success' : run.status === 'failed' ? 'failed' : 'pending']"><i></i></span><div class="backup-version-content"><div class="backup-version-heading"><div><strong>{{ run.archive ? run.archive.split('/').at(-1) : '备份任务' }}</strong><small>{{ formatTime(run.started_at) }} · {{ run.trigger === 'scheduled' ? '定时' : '手动' }}</small></div><a v-if="run.status === 'succeeded'" class="icon-button small backup-download" :href="`/api/v1/backups/runs/${run.id}/download`" :title="`下载 ${run.archive}`" :aria-label="`下载 ${run.archive}`"><Download :size="15" /></a></div><div class="backup-version-status"><span :class="['status-pill', run.status === 'succeeded' ? 'status-up' : run.status === 'failed' ? 'status-down' : 'status-unknown']"><i></i>本地 {{ run.status === 'succeeded' ? '已完成' : run.status === 'failed' ? '失败' : '执行中' }}</span><span :class="['cos-state', `cos-${run.cos_status || 'unknown'}`]"><i></i>{{ cosStatusLabel(run.cos_status) }}</span><span v-if="run.size_bytes != null" class="backup-version-size">{{ formatBytes(run.size_bytes) }}</span></div><div v-if="run.sha256" class="backup-checksum"><span>SHA-256</span><code>{{ run.sha256 }}</code></div><small v-if="run.error || run.cos_error" class="row-error">{{ run.error || run.cos_error }}</small></div></article></div></section>
        </template>

        <template v-else-if="page === 'backup-service'">
          <div class="empty-state detail-loading"><LoaderCircle class="spin" :size="22" /><span>读取备份记录中</span><RouterLink to="/backups">返回备份管理</RouterLink></div>
        </template>

        <template v-else-if="page === 'service-detail'">
          <div v-if="!detailService" class="empty-state detail-loading"><LoaderCircle class="spin" :size="22" /><span>读取服务详情中</span><RouterLink to="/services">返回服务列表</RouterLink></div>
          <template v-else>
            <div class="page-heading detail-heading"><div><RouterLink class="back-link" to="/services"><ArrowLeft :size="14" />所有服务</RouterLink><p class="eyebrow">SERVICE DETAIL</p><h1>{{ detailService.name }}</h1><p class="heading-copy">{{ detailService.url }}</p></div><button class="button button-primary" :disabled="busy" @click="checkService(detailService)"><RefreshCw :size="15" :class="{ spin: busy }" />立即检查</button></div>
            <section class="detail-overview">
              <div><span class="detail-label">当前状态</span><span :class="['status-pill', `status-${detailService.state.status}`]"><i></i>{{ statusLabel(detailService.state.status) }}</span></div>
              <div><span class="detail-label">HTTP 响应</span><strong>{{ detailService.state.http_status ? `HTTP ${detailService.state.http_status}` : '—' }}</strong></div>
              <div><span class="detail-label">响应时间</span><strong>{{ detailService.state.latency_ms == null ? '—' : `${detailService.state.latency_ms} ms` }}</strong></div>
              <div><span class="detail-label">最近成功</span><strong>{{ formatTime(detailService.state.last_success_at) }}</strong></div>
              <div><span class="detail-label">连续失败</span><strong>{{ detailService.state.consecutive_failures }} / {{ detailService.failure_threshold }}</strong></div>
              <div><span class="detail-label">容器</span><strong>{{ detailService.container_name ? `${detailService.container_name} · ${detailService.state.container_status || '未知'}` : '未关联' }}</strong></div>
            </section>
            <section class="chart-section detail-chart"><div class="section-heading"><div><h2>探活响应时间</h2><p>最近 24 小时的检查记录</p></div><span class="sample-count">{{ serviceSamples.length }} 次检查</span></div><div v-if="serviceSamples.length < 2" class="chart-placeholder"><span>历史记录积累中</span><small>检查结果会自动保存在本机</small></div><svg v-else class="service-history-chart" viewBox="0 0 600 160" role="img" aria-label="服务探活响应时间趋势"><g class="history-grid"><line v-for="line in [20, 48, 76, 104, 132]" :key="line" x1="8" x2="592" :y1="line" :y2="line" /></g><polyline :points="serviceChartPoints(serviceSamples)" /></svg></section>
            <section class="service-list"><div class="section-heading"><div><h2>最近检查</h2><p>检查间隔 {{ detailService.interval_seconds }} 秒 · 失败阈值 {{ detailService.failure_threshold }} 次</p></div><span class="sample-count">预期 HTTP {{ detailService.expected_status }}</span></div><div v-if="!serviceSamples.length" class="overview-empty">尚无检查记录</div><div v-else class="history-list"><div v-for="sample in [...serviceSamples].reverse().slice(0, 20)" :key="sample.checked_at" class="history-row"><span :class="['history-mark', `status-${sample.status}`]"><i></i></span><time>{{ formatTime(sample.checked_at) }}</time><span :class="['status-pill', `status-${sample.status}`]"><i></i>{{ statusLabel(sample.status) }}</span><span class="latency">{{ sample.latency_ms == null ? '—' : `${sample.latency_ms} ms` }}</span><span class="history-http">{{ sample.http_status ? `HTTP ${sample.http_status}` : sample.error || '—' }}</span></div></div></section>
          </template>
        </template>
        <footer class="page-footer"><span>HAVEN MONITORING</span><span><span class="online-dot"></span>系统运行正常</span></footer>
      </div>
    </div>
  </div>
</template>
