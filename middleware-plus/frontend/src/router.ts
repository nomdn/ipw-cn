import { createRouter, createWebHashHistory } from 'vue-router'
import DashboardView from './views/DashboardView.vue'
import NodeConfigView from './views/NodeConfigView.vue'
import NodesView from './views/NodesView.vue'
import NodeUpgradeView from './views/NodeUpgradeView.vue'
import ProbesView from './views/ProbesView.vue'
import ProbeDispatchView from './views/ProbeDispatchView.vue'
import SettingsView from './views/SettingsView.vue'

// 用 hash 模式：前端产物是纯静态文件，由 Nginx 直接托管，
// 不需要 server 端为每个子路由做 index.html 回退。
export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', redirect: '/dashboard' },
    { path: '/dashboard', component: DashboardView },
    { path: '/nodes/list', component: NodesView, props: { mode: 'list' } },
    { path: '/nodes/auth', component: NodesView, props: { mode: 'auth' } },
    { path: '/nodes/config', component: NodeConfigView },
    { path: '/nodes/upgrade', component: NodeUpgradeView },
    { path: '/probes/all', component: ProbesView, props: { mode: 'all' } },
    { path: '/probes/failed', component: ProbesView, props: { mode: 'failed' } },
    { path: '/probes/dispatch', component: ProbeDispatchView },
    { path: '/settings/admins', component: SettingsView, props: { mode: 'admins' } },
    { path: '/settings/instance', component: SettingsView, props: { mode: 'instance' } },
    { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
  ],
})
