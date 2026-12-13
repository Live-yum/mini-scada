// 一级/二级导航模型：单一来源，供 App 外壳与路由共用。
export interface NavItem {
  key: string
  label: string
  route: string
  group?: string
  /** 进入该二级页面时使用的简短说明，用于面包屑与标题下方。 */
  hint?: string
  /** 兼容旧链接，仅参与面包屑，不显示在主菜单。 */
  hidden?: boolean
}
export interface NavSection {
  key: string
  label: string
  /** 24x24 描边图标 path 数据（与顶部栏保持一致风格）。 */
  icon: string
  items: NavItem[]
}
export interface NavMatch {
  section: NavSection
  item: NavItem
  /** 详情层级面包屑，如“连接详情”“编辑画面”。 */
  detail?: string
}

const ICON = {
  grid: 'M3 3h7v7H3zM14 3h7v7h-7zM14 14h7v7h-7zM3 14h7v7H3z',
  plug: 'M4 20l5-5m-4-3 7 7 3-3-7-7zM20 4l-5 5m4 3-7-7-3 3 7 7zM6 16l-2 2m12-12 2-2',
  screen: 'M2 4h20v14H2zM9 21h6m-3-3v3M6 8h4v6H6zm8 0h4m-4 3h4m-4 3h4',
  gear: 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.01a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z',
} as const

export const NAV_SECTIONS: NavSection[] = [
  {
    key: 'overview', label: '总览', icon: ICON.grid,
    items: [{ key: 'overview', label: '运行概览', route: '/overview', hint: '系统状态与快捷入口' }],
  },
  {
    key: 'system', label: '基础', icon: ICON.gear,
    items: [
      { key: 'settings-general', label: '基础设置', route: '/settings/general', hint: '时区与基础运行参数' },
      { key: 'settings-historian', label: '历史数据库', route: '/settings/historian', hint: 'IoTDB 连接、凭据与保留' },
      { key: 'settings-limits', label: '采集与导入限制', route: '/settings/limits', hint: '导入与采集上限' },
      { key: 'settings-status', label: '运行状态', route: '/settings/status', hint: '队列、磁盘与诊断' },
      { key: 'settings-logs', label: '日志', route: '/settings/logs', hint: '管理操作记录与导出' },
      { key: 'settings-backup', label: '备份恢复', route: '/settings/backup', hint: '在线备份任务与恢复' },
      { key: 'settings-security', label: '管理员安全', route: '/settings/security', hint: '修改密码与会话' },
    ],
  },
  {
    key: 'access', label: '物联网', icon: ICON.plug,
    items: [
      { key: 'connections', group: '设备互联', label: '设备接入', route: '/connections', hint: '采集连接、启停与测试' },
      { key: 'devices', group: '设备互联', label: '设备视图', route: '/devices', hint: '按设备标签聚合的测点只读视图' },
      { key: 'points', group: '设备互联', label: '测点管理', route: '/points', hint: '测点、绑定与批量维护' },
      { key: 'point-import', group: '设备互联', label: '点表导入', route: '/points/import', hint: '模板预览、逐行诊断与提交' },
      { key: 'realtime', group: '数据管理', label: '数据监测', route: '/realtime', hint: '最新值、质量与连接状态' },
      { key: 'history', group: '数据管理', label: '趋势分析', route: '/history', hint: '历史查询、曲线与统计' },
      { key: 'alarms', group: '数据管理', label: '报警管理', route: '/alarms', hint: '配置报警规则、查看和确认报警事件' },
    ],
  },
  {
    key: 'scada', label: '可视化', icon: ICON.screen,
    items: [
      { key: 'screens', label: '组态开发', route: '/screens', hint: '画面目录、草稿与发布' },
      // 旧路由仍可恢复或清理遗留暂存批次，新导入入口在编辑器内。
      { key: 'versions', label: '版本与发布', route: '/screens/versions', hidden: true },
      { key: 'imports', label: '导入任务', route: '/imports', hidden: true },
    ],
  },
]

const SECTION_BY_KEY = new Map(NAV_SECTIONS.map(section => [section.key, section]))
const ITEM_INDEX = new Map<string, { section: NavSection; item: NavItem }>()
for (const section of NAV_SECTIONS) {
  for (const item of section.items) ITEM_INDEX.set(section.key + '/' + item.key, { section, item })
}

interface RouteRule {
  test: (path: string) => boolean
  section: string
  item: string
  detail?: string
}

// 顺序即优先级：更具体的路径必须排在前面。
const RULES: RouteRule[] = [
  { test: path => path === '/overview', section: 'overview', item: 'overview' },
  { test: path => path.startsWith('/points/import'), section: 'access', item: 'point-import' },
  { test: path => path === '/points', section: 'access', item: 'points' },
  { test: path => path === '/devices', section: 'access', item: 'devices' },
  { test: path => path === '/connections', section: 'access', item: 'connections' },
  { test: path => /^\/connections\/[^/]+$/.test(path), section: 'access', item: 'connections', detail: '连接详情' },
  { test: path => path === '/realtime', section: 'access', item: 'realtime' },
  { test: path => path === '/alarms', section: 'access', item: 'alarms' },
  { test: path => path.startsWith('/history'), section: 'access', item: 'history' },
  { test: path => path === '/screens/versions', section: 'scada', item: 'versions' },
  { test: path => /^\/screens\/[^/]+\/versions$/.test(path), section: 'scada', item: 'screens', detail: '版本与发布' },
  { test: path => /^\/screens\/[^/]+\/edit$/.test(path), section: 'scada', item: 'screens', detail: '编辑画面' },
  { test: path => path === '/screens', section: 'scada', item: 'screens' },
  { test: path => path === '/imports', section: 'scada', item: 'imports' },
  { test: path => /^\/imports\/[^/]+$/.test(path), section: 'scada', item: 'imports', detail: '导入任务详情' },
]

const SETTINGS_ITEMS: Record<string, string> = {
  general: 'settings-general',
  historian: 'settings-historian',
  limits: 'settings-limits',
  status: 'settings-status',
  logs: 'settings-logs',
  backup: 'settings-backup',
  security: 'settings-security',
}

export function resolveNav(path: string): NavMatch {
  const clean = (path || '/').split('?')[0] || '/'
  if (clean === '/settings' || clean.startsWith('/settings/')) {
    const key = SETTINGS_ITEMS[settingsSectionKey(clean)]
    const found = ITEM_INDEX.get('system/' + key) || ITEM_INDEX.get('system/settings-general')!
    return { ...found }
  }
  for (const rule of RULES) {
    if (!rule.test(clean)) continue
    const found = ITEM_INDEX.get(rule.section + '/' + rule.item)
    if (!found) break
    return { ...found, detail: rule.detail }
  }
  const fallback = ITEM_INDEX.get('overview/overview')!
  return { ...fallback }
}

export function settingsSectionKey(path: string): string {
  const match = /^\/settings\/([a-z-]+)$/.exec((path || '').split('?')[0])
  const allowed = new Set(['general', 'historian', 'limits', 'status', 'logs', 'backup', 'security'])
  return match && allowed.has(match[1]) ? match[1] : 'general'
}

export function getSection(key: string): NavSection | undefined {
  return SECTION_BY_KEY.get(key)
}
