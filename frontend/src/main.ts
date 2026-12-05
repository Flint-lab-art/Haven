import { createApp, defineComponent, h } from 'vue'
import App from './App.vue'
import './style.css'
import { createRouter, createWebHistory } from 'vue-router'

const routeMarker = defineComponent({ setup: () => () => h('span', { hidden: true }) })

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'overview', component: routeMarker },
    { path: '/login', name: 'login', component: routeMarker },
    { path: '/host', name: 'host', component: routeMarker },
    { path: '/services', name: 'services', component: routeMarker },
    { path: '/backups', name: 'backups', component: routeMarker },
    { path: '/backups/:service', name: 'backup-service', component: routeMarker },
    { path: '/services/:id', name: 'service-detail', component: routeMarker },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

createApp(App).use(router).mount('#app')
