import { createRouter, createWebHashHistory } from 'vue-router'
import { channelReturn,workspaceID } from '../features/connections/connectionWorkspace'

// 管理端路由：每个业务页面一个独立地址；旧地址（#/connections、#/points 等）继续可用。
// 运行态 /view/:slug 不走这里，由 main.ts 直接挂载只读运行组件。
export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', redirect: '/overview' },
    { path: '/overview', name: 'overview', component: () => import('../features/overview/pages/OverviewView.vue') },
    { path: '/connections/:id?', name: 'connections', component: () => import('../features/connections/pages/ConnectionsView.vue'), props: true },
    { path: '/points', name: 'points', component: () => import('../features/points/pages/PointsView.vue'), props: route=>({channelContext:channelReturn(route.query),maintenancePointId:workspaceID(route.query.editPoint)}) },
    { path: '/devices', name: 'devices', component: () => import('../features/devices/pages/DevicesView.vue'), props: route=>({channelContext:channelReturn(route.query)}) },
    { path: '/points/import', name: 'point-import', component: () => import('../features/points/pages/PointsImportView.vue') },
    { path: '/realtime', name: 'realtime', component: () => import('../features/realtime/pages/RealtimeView.vue') },
    { path: '/alarms', name: 'alarms', component: () => import('../features/alarms/pages/AlarmView.vue') },
    { path: '/history', name: 'history', component: () => import('../features/history/pages/HistoryView.vue') },
    { path: '/screens', name: 'screens', component: () => import('../features/screens/pages/ScreensView.vue') },
    { path: '/screens/versions', name: 'screen-versions-index', component: () => import('../features/screens/pages/ScreenVersionsView.vue') },
    { path: '/screens/:id/edit', name: 'screen-edit', component: () => import('../features/screens/pages/EditorView.vue'), props: true, meta: { fullscreen: true } },
    { path: '/screens/:id/versions', name: 'screen-versions', component: () => import('../features/screens/pages/ScreenVersionsView.vue'), props: true },
    { path: '/imports/:id?', name: 'imports', component: () => import('../features/imports/pages/ImportsView.vue'), props: true },
    { path: '/settings', redirect: '/settings/general' },
    { path: '/settings/:section(general|historian|limits|status|logs|backup|security)', name: 'settings', component: () => import('../features/settings/pages/SettingsView.vue'), props: true },
    { path: '/:pathMatch(.*)*', redirect: '/overview' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

export default router
