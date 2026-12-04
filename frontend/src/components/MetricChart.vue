<script setup lang="ts">
import { computed } from 'vue'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, Filler, Tooltip } from 'chart.js'
import { Line } from 'vue-chartjs'
import type { ChartOptions } from 'chart.js'
import type { HostSample } from '../types'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Filler, Tooltip)

const props = defineProps<{ title: string; samples: HostSample[]; field: 'cpu_percent' | 'memory_percent' | 'disk_percent'; color: string }>()

const chartData = computed(() => ({
  labels: props.samples.map((sample) => new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit' }).format(sample.sampled_at * 1000)),
  datasets: [{
    data: props.samples.map((sample) => sample[props.field]),
    borderColor: props.color,
    backgroundColor: `${props.color}18`,
    borderWidth: 2,
    pointRadius: 0,
    pointHitRadius: 12,
    fill: true,
    tension: 0.32,
  }],
}))

const options: ChartOptions<'line'> = {
  responsive: true,
  maintainAspectRatio: false,
  animation: false,
  interaction: { intersect: false, mode: 'index' },
  plugins: {
    legend: { display: false },
    tooltip: { displayColors: false, callbacks: { label: (context) => `${Number(context.raw).toFixed(1)}%` } },
  },
  scales: {
    x: { grid: { display: false }, border: { display: false }, ticks: { maxTicksLimit: 5, color: '#8a9698', font: { size: 10 }, maxRotation: 0 } },
    y: { min: 0, max: 100, border: { display: false, dash: [3, 4] }, grid: { color: '#e8edeb' }, ticks: { stepSize: 25, color: '#8a9698', padding: 8, font: { size: 10 }, callback: (value) => `${value}%` } },
  },
}
</script>

<template>
  <article class="chart-card">
    <div class="chart-card-heading"><h3>{{ title }}</h3><span class="chart-unit">%</span></div>
    <div v-if="samples.length" class="chart-canvas"><Line :data="chartData" :options="options" /></div>
    <div v-else class="chart-placeholder"><span>采样数据积累中</span><small>资源数据每分钟更新</small></div>
  </article>
</template>
