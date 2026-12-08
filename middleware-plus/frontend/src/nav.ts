import type { Component } from 'vue'
import { ActivityIcon, LayoutDashboardIcon, ServerIcon, SettingsIcon } from '@lucide/vue'

export type NavLink = { key: string; label: string; path: string }
// title 为空表示这组不需要分组标题（只有一组时标题会和产品名重复）
export type NavGroup = { title: string; items: NavLink[] }
export type NavItem = {
  key: string
  label: string
  icon: Component
  path: string
  groups?: NavGroup[]
}

// 一级导轨 = 产品域，二级栏 = 该域下的资源类型。
// 仪表板是单页，按参考站点的做法不挂二级栏，内容直接铺满。
export const NAV: NavItem[] = [
  {
    key: 'dashboard',
    label: '仪表板',
    icon: LayoutDashboardIcon,
    path: '/dashboard',
  },
  {
    key: 'nodes',
    label: '节点',
    icon: ServerIcon,
    path: '/nodes/list',
    groups: [
      {
        title: '',
        items: [
          { key: 'list', label: '节点列表', path: '/nodes/list' },
          { key: 'auth', label: '接入凭据', path: '/nodes/auth' },
          { key: 'config', label: '节点配置', path: '/nodes/config' },
          { key: 'upgrade', label: '节点升级', path: '/nodes/upgrade' },
        ],
      },
    ],
  },
  {
    key: 'probes',
    label: '拨测',
    icon: ActivityIcon,
    path: '/probes/all',
    groups: [
      {
        title: '',
        items: [
          { key: 'all', label: '全部明细', path: '/probes/all' },
          { key: 'failed', label: '失败请求', path: '/probes/failed' },
          { key: 'dispatch', label: '下发拨测', path: '/probes/dispatch' },
        ],
      },
    ],
  },
  {
    key: 'settings',
    label: '设置',
    icon: SettingsIcon,
    path: '/settings/admins',
    groups: [
      {
        title: '通用',
        items: [{ key: 'admins', label: '管理员', path: '/settings/admins' }],
      },
      {
        title: '实例',
        items: [{ key: 'instance', label: '实例信息', path: '/settings/instance' }],
      },
    ],
  },
]

export function navByPath(path: string): NavItem {
  const seg = path.split('/')[1] || 'dashboard'
  return NAV.find((n) => n.key === seg) ?? NAV[0]
}
