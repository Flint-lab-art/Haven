<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Activity, ChevronDown, CircleAlert, Clock3, Cpu, HardDrive, Layers3, LoaderCircle, LockKeyhole, LogOut, MemoryStick, Plus, RefreshCw, Server, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { api } from './api'
import type { HostMetrics, HostSample, MonitoredService } from './types'
import MetricChart from './components/MetricChart.vue'

type Page = 'host' | 'services'
const page = ref<Page>('host')
const hours = ref(24)
const host = ref<HostMetrics | null>(null)
const samples = ref<HostSample[]>([])
const services = ref<MonitoredService[]>([])
const authenticated = ref(false)
const setupRequired = ref(false)
const busy = ref(false)
const refreshing = ref(false)
const error = ref('')
const initToken = ref('')
const enrollment = ref<{ secret: string; otpauth_uri: string } | null>(null)
const code = ref('')
const serviceForm = ref({ name: '', url: '', interval_seconds: 60, failure_threshold: 2, expected_status: 200, container_name: '' })
let refreshTimer: number | undefined

const upCount = computed(() => services.value.filter((service) => service.state.status === 'up').length)
const downCount = computed(() => services.value.filter((service) => service.state.status === 'down').length)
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

async function loadDashboard() {
  error.value = ''
  refreshing.value = true
  try {
    await Promise.all([loadHost(), loadServices()])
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
    await loadDashboard()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '验证码无效'
  } finally {
    busy.value = false
  }
}

async function signOut() {
  await api.logout()
  authenticated.value = false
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
    await loadServices()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '检查失败'
  } finally {
    busy.value = false
  }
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

onMounted(async () => {
  try {
    const state = await api.setup()
    setupRequired.value = state.setup_required
    if (!state.setup_required) {
      try {
        await api.status()
        authenticated.value = true
        await loadDashboard()
      } catch {
        authenticated.value = false
      }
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
  </main>

  <div v-else class="app-shell">
    <aside class="sidebar">
      <div class="brand"><span class="brand-mark"><Activity :size="20" /></span><span>haven<span class="brand-period">.</span></span></div>
      <div class="side-label">监控</div>
      <nav class="side-nav" aria-label="主导航">
        <button :class="['nav-item', { active: page === 'host' }]" @click="page = 'host'"><Server :size="17" /><span>主机资源</span><span v-if="page === 'host'" class="nav-indicator"></span></button>
        <button :class="['nav-item', { active: page === 'services' }]" @click="page = 'services'"><Layers3 :size="17" /><span>服务监控</span><span v-if="downCount" class="nav-count">{{ downCount }}</span></button>
      </nav>
      <div class="sidebar-spacer"></div>
      <div class="host-mini"><span class="online-dot"></span><span>本机运行中</span><ChevronDown :size="14" /></div>
      <button class="profile-button" @click="signOut"><span class="avatar">H</span><span class="profile-name">管理员<small>个人实例</small></span><LogOut :size="16" /></button>
    </aside>

    <div class="main-column">
      <header class="topbar">
        <div class="breadcrumbs"><span>控制台</span><span class="crumb-slash">/</span><strong>{{ page === 'host' ? '主机资源' : '服务监控' }}</strong></div>
        <div class="top-actions"><span class="secure-badge"><ShieldCheck :size="14" />安全连接</span><button class="icon-button" title="刷新数据" aria-label="刷新数据" :disabled="refreshing" @click="loadDashboard"><RefreshCw :size="17" :class="{ spin: refreshing }" /></button></div>
      </header>

      <div class="content-wrap">
        <div v-if="error" class="error-banner page-error"><CircleAlert :size="17" />{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>

        <template v-if="page === 'host'">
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

        <template v-else>
          <div class="page-heading"><div><p class="eyebrow">SERVICE HEALTH</p><h1>服务监控</h1><p class="heading-copy">HTTP 探活与 Docker 容器状态</p></div><div class="service-summary"><span><i class="summary-dot good"></i>{{ upCount }} 正常</span><span><i class="summary-dot bad"></i>{{ downCount }} 异常</span></div></div>
          <section class="add-service"><div class="section-heading"><div><h2>添加监控目标</h2><p>配置服务地址，可选关联本机 Docker 容器</p></div><span class="form-marker"><Plus :size="15" />新目标</span></div><form class="service-form" @submit.prevent="createService"><label>服务名称<input v-model.trim="serviceForm.name" required maxlength="120" placeholder="例如：Home Assistant" /></label><label class="url-field">健康检查地址<input v-model.trim="serviceForm.url" required type="url" placeholder="http://127.0.0.1:8123/health" /></label><label>容器名称 <span class="optional">可选</span><input v-model.trim="serviceForm.container_name" maxlength="128" placeholder="home-assistant" /></label><label>检查间隔<input v-model.number="serviceForm.interval_seconds" type="number" min="30" max="86400" required /><small>秒</small></label><label>失败阈值<input v-model.number="serviceForm.failure_threshold" type="number" min="1" max="10" required /><small>次</small></label><label>预期状态码<input v-model.number="serviceForm.expected_status" type="number" min="100" max="599" required /></label><button class="button button-primary add-button" type="submit" :disabled="busy"><Plus :size="16" />添加服务</button></form></section>
          <section class="service-list"><div class="section-heading"><div><h2>监控目标</h2><p>{{ services.length }} 个已配置服务 · 每 15 秒刷新</p></div><button class="button button-quiet" :disabled="refreshing" @click="loadServices"><RefreshCw :size="15" :class="{ spin: refreshing }" />刷新</button></div>
            <div v-if="!services.length" class="empty-state"><div class="empty-icon"><Layers3 :size="22" /></div><h3>还没有监控目标</h3><p>添加第一个服务地址，开始检查 HTTP 可用性。</p></div>
            <div v-else class="table-wrap"><table><thead><tr><th>服务</th><th>状态</th><th>容器</th><th>响应</th><th>最近检查</th><th>间隔</th><th aria-label="操作"></th></tr></thead><tbody><tr v-for="service in services" :key="service.id"><td><div class="service-name"><span class="service-symbol"><Server :size="16" /></span><span><strong>{{ service.name }}</strong><small>{{ service.url }}</small></span></div></td><td><span :class="['status-pill', `status-${service.state.status}`]"><i></i>{{ statusLabel(service.state.status) }}</span><small v-if="service.state.error" class="row-error">{{ service.state.error }}</small></td><td><span v-if="service.container_name" class="container-label"><span :class="['container-dot', { healthy: service.state.container_status === 'running' }]" />{{ service.container_name }}</span><span v-else class="muted-text">未关联</span></td><td><span class="latency">{{ service.state.latency_ms == null ? '—' : `${service.state.latency_ms} ms` }}</span><small v-if="service.state.http_status" class="http-code">HTTP {{ service.state.http_status }}</small></td><td>{{ formatTime(service.state.last_checked_at) }}</td><td>每 {{ service.interval_seconds }} 秒</td><td><div class="row-actions"><button class="icon-button small" title="立即检查" aria-label="立即检查" :disabled="busy" @click="checkService(service)"><RefreshCw :size="15" /></button><button class="icon-button small delete-button" title="删除目标" aria-label="删除目标" @click="removeService(service)"><Trash2 :size="15" /></button></div></td></tr></tbody></table></div>
          </section>
        </template>
        <footer class="page-footer"><span>HAVEN MONITORING</span><span><span class="online-dot"></span>系统运行正常</span></footer>
      </div>
    </div>
  </div>
</template>
