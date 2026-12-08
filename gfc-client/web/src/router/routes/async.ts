import type { AppRouteRecord } from '@/router/types'

const Layout = () => import('@/layout/index.vue')
const Placeholder = () => import('@/views/shared/SectionPlaceholder.vue')
const DashboardPage = () => import('@/views/overview/dashboard/index.vue')
const DevicePage = () => import('@/views/overview/device/index.vue')
const AlertsPage = () => import('@/views/overview/alerts/index.vue')
const HealthPage = () => import('@/views/overview/health/index.vue')
const NetworkWizardPage = () => import('@/views/network/wizard/index.vue')
const NetworkSummaryPage = () => import('@/views/network/summary/index.vue')
const NetworkRoutingTablePage = () => import('@/views/network/routing-table/index.vue')
const NetworkUciInterfacesPage = () => import('@/views/network/interfaces-uci/index.vue')
const NetworkIfaceEditPage = () => import('@/views/network/interfaces-uci/edit.vue')
const NetworkDevicesPage = () => import('@/views/network/devices/index.vue')
const NetworkDeviceEditPage = () => import('@/views/network/devices/edit.vue')
const NetworkWanPage = () => import('@/views/network/wan/index.vue')
const NetworkLanPage = () => import('@/views/network/lan/index.vue')
const NetworkDhcpPage = () => import('@/views/network/dhcp/index.vue')
const DnsServicePage = () => import('@/views/network/dns-service/index.vue')
const NetworkRoutesPage = () => import('@/views/network/routes/index.vue')
const NetworkVlanPage = () => import('@/views/network/vlan/index.vue')
const NetworkInterfacesPage = () => import('@/views/network/interfaces/index.vue')
const NetworkTrafficPage = () => import('@/views/network/traffic/index.vue')
const VpnServicesPage = () => import('@/views/vpn/index.vue')
const PolicySummaryPage = () => import('@/views/policy/summary/index.vue')
const PolicyDnsListsPage = () => import('@/views/policy/dns-lists/index.vue')
const PolicyProxyGroupsPage = () => import('@/views/policy/proxy-groups/index.vue')
const PolicyRoutingPage = () => import('@/views/policy/routing/index.vue')
const PolicyPolicyRoutingPage = () => import('@/views/policy/policy-routing/index.vue')
const PolicyRuleSetsPage = () => import('@/views/policy/rule-sets/index.vue')
const PolicyDataSourcesPage = () => import('@/views/policy/data-sources/index.vue')
const PolicyFirewallPage = () => import('@/views/policy/firewall/index.vue')
const PolicyFirewallPoliciesPage = () => import('@/views/policy/firewall-policies/index.vue')
const PolicyObjectsPage = () => import('@/views/policy/objects/index.vue')
const PolicyPreviewPage = () => import('@/views/policy/preview/index.vue')
const ConnectivityActivationPage = () => import('@/views/connectivity/activation/index.vue')
const ConnectivityNodesPage = () => import('@/views/connectivity/nodes/index.vue')
const ConnectivityAgentPage = () => import('@/views/connectivity/agent/index.vue')
const MaintenanceServicesPage = () => import('@/views/maintenance/services/index.vue')
const MaintenanceLogsPage = () => import('@/views/maintenance/logs/index.vue')
const MaintenanceDataplanePage = () => import('@/views/maintenance/dataplane/index.vue')
const MaintenanceUpgradePage = () => import('@/views/maintenance/upgrade/index.vue')
const MaintenanceSettingsPage = () => import('@/views/maintenance/settings/index.vue')
const MaintenanceDiagnosticsPage = () => import('@/views/maintenance/diagnostics/index.vue')

function page(path: string, name: string, title: string, auths: string[]): AppRouteRecord {
  return {
    path,
    name,
    component: Placeholder,
    meta: { title, auths },
  }
}

export const asyncRoutes: AppRouteRecord[] = [
  {
    path: '/overview',
    name: 'Overview',
    component: Layout,
    redirect: '/overview/dashboard',
    meta: { title: '概览', icon: 'overview', rank: 1 },
    children: [
      { path: 'dashboard', name: 'OverviewDashboard', component: DashboardPage, meta: { title: 'Dashboard', auths: ['overview:read'] } },
      { path: 'device', name: 'OverviewDevice', component: DevicePage, meta: { title: '设备状态', auths: ['overview:read'] } },
      { path: 'network-summary', name: 'OverviewNetworkSummary', component: NetworkSummaryPage, meta: { title: '网络总览', auths: ['network:read'] } },
      { path: 'routing-table', name: 'OverviewRoutingTable', component: NetworkRoutingTablePage, meta: { title: '路由表预览', auths: ['network:read'] } },
      { path: 'alerts', name: 'OverviewAlerts', component: AlertsPage, meta: { title: '告警中心', auths: ['overview:read'] } },
      { path: 'health', name: 'OverviewHealth', component: HealthPage, meta: { title: '健康度', auths: ['overview:read'] } },
    ],
  },
  {
    path: '/network',
    name: 'Network',
    component: Layout,
    redirect: '/network/wizard',
    meta: { title: '网络', icon: 'network', rank: 2 },
    children: [
      { path: 'wizard', name: 'NetworkWizard', component: NetworkWizardPage, meta: { title: '设备模式', auths: ['network:read'] } },
      { path: 'summary', redirect: '/overview/network-summary', meta: { title: '网络总览', hidden: true } },
      { path: 'routing-table', redirect: '/overview/routing-table', meta: { title: '路由表预览', hidden: true } },
      { path: 'interfaces-uci', name: 'NetworkUciInterfaces', component: NetworkUciInterfacesPage, meta: { title: '网络接口', auths: ['network:read'] } },
      { path: 'interfaces-uci/create', name: 'NetworkIfaceCreate', component: NetworkIfaceEditPage, meta: { title: '添加新接口', auths: ['network:read'], hidden: true, activeMenu: '/network/interfaces-uci' } },
      { path: 'interfaces-uci/:name', name: 'NetworkIfaceDetail', component: NetworkIfaceEditPage, meta: { title: '接口配置', auths: ['network:read'], hidden: true, activeMenu: '/network/interfaces-uci' } },
      { path: 'devices', name: 'NetworkDevices', component: NetworkDevicesPage, meta: { title: '网络设备', auths: ['network:read'] } },
      { path: 'devices/create', name: 'NetworkDeviceCreate', component: NetworkDeviceEditPage, meta: { title: '添加设备配置', auths: ['network:read'], hidden: true, activeMenu: '/network/devices' } },
      { path: 'devices/:name', name: 'NetworkDeviceDetail', component: NetworkDeviceEditPage, meta: { title: '设备参数设置', auths: ['network:read'], hidden: true, activeMenu: '/network/devices' } },
      { path: 'wan', name: 'NetworkWan', component: NetworkWanPage, meta: { title: 'WAN 配置', auths: ['network:wan:read'], hidden: true } },
      { path: 'lan', name: 'NetworkLan', component: NetworkLanPage, meta: { title: 'LAN / 桥接', auths: ['network:lan:read'], hidden: true } },
      { path: 'dhcp', name: 'NetworkDhcp', component: NetworkDhcpPage, meta: { title: 'DHCP 服务', auths: ['network:dhcp:read'], hidden: true, activeMenu: '/network/interfaces-uci' } },
      { path: 'dns-service', name: 'NetworkDnsService', component: DnsServicePage, meta: { title: 'DNS 服务', auths: ['network:dns:read'] } },
      { path: 'dns-upstream', redirect: '/network/dns-service', meta: { title: 'DNS 上游', hidden: true } },
      { path: 'routes', name: 'NetworkRoutes', component: NetworkRoutesPage, meta: { title: '静态路由', auths: ['network:routes:read'] } },
      { path: 'vlan', name: 'NetworkVlan', component: NetworkVlanPage, meta: { title: 'VLAN', auths: ['network:vlan:read'] } },
      { path: 'interfaces', name: 'NetworkInterfaces', component: NetworkInterfacesPage, meta: { title: '接口管理', auths: ['network:interfaces:read'], hidden: true } },
      { path: 'traffic', name: 'NetworkTraffic', component: NetworkTrafficPage, meta: { title: '接口流量', auths: ['network:read'] } },
    ],
  },
  {
    path: '/vpn',
    name: 'Vpn',
    component: Layout,
    redirect: '/vpn/services',
    meta: { title: '虚拟专网', icon: 'vpn', rank: 3 },
    children: [
      { path: 'services', name: 'VpnServices', component: VpnServicesPage, meta: { title: 'VPN 服务', auths: ['vpn:read'] } },
    ],
  },
  {
    path: '/policy',
    name: 'Policy',
    component: Layout,
    redirect: '/policy/summary',
    meta: { title: '策略', icon: 'policy', rank: 4 },
    children: [
      { path: 'summary', name: 'PolicySummary', component: PolicySummaryPage, meta: { title: '策略总览', auths: ['policy:read'] } },
      { path: 'policy-routing', name: 'PolicyPolicyRouting', component: PolicyPolicyRoutingPage, meta: { title: '策略路由', auths: ['policy:routing:read'] } },
      { path: 'objects', name: 'PolicyObjects', component: PolicyObjectsPage, meta: { title: '对象管理', auths: ['policy:objects:read'] } },
      { path: 'data-sources', name: 'PolicyDataSources', component: PolicyDataSourcesPage, meta: { title: '数据源', auths: ['policy:rules:read'] } },
      { path: 'preview', name: 'PolicyPreview', component: PolicyPreviewPage, meta: { title: '策略预览', auths: ['policy:preview:read'] } },
      { path: 'dns-split', name: 'PolicyDnsSplit', component: PolicyDnsListsPage, meta: { title: 'DNS 分流', auths: ['policy:dns:read'], hidden: true, activeMenu: '/network/dns-service' } },
      { path: 'domain-lists', name: 'PolicyDomainLists', component: PolicyDnsListsPage, meta: { title: '域名列表', auths: ['policy:dns:read'], hidden: true, activeMenu: '/network/dns-service' } },
      { path: 'proxy-groups', name: 'PolicyProxyGroups', component: PolicyProxyGroupsPage, meta: { title: '代理策略组', auths: ['policy:group:read'] } },
      { path: 'routing', name: 'PolicyRouting', component: PolicyRoutingPage, meta: { title: '代理模式', auths: ['policy:routing:read'] } },
      { path: 'firewall-policies', name: 'PolicyFirewallPolicies', component: PolicyFirewallPoliciesPage, meta: { title: '防火墙策略', auths: ['policy:firewall:read'] } },
      { path: 'firewall', name: 'PolicyFirewall', component: PolicyFirewallPage, meta: { title: 'nftables', auths: ['policy:firewall:read'] } },
      { path: 'geosite', name: 'PolicyGeosite', redirect: '/policy/data-sources', meta: { title: 'GeoSite 规则', auths: ['policy:rules:read'], hidden: true, activeMenu: '/policy/data-sources' } },
      { path: 'geoip', name: 'PolicyGeoip', redirect: '/policy/data-sources', meta: { title: 'GeoIP 规则', auths: ['policy:rules:read'], hidden: true, activeMenu: '/policy/data-sources' } },
      { path: 'rule-sets', name: 'PolicyRuleSets', redirect: '/policy/data-sources', meta: { title: '规则集管理', auths: ['policy:rules:read'], hidden: true, activeMenu: '/policy/data-sources' } },
    ],
  },
  {
    path: '/connectivity',
    name: 'Connectivity',
    component: Layout,
    redirect: '/connectivity/activation',
    meta: { title: '线路', icon: 'connectivity', rank: 5 },
    children: [
      { path: 'summary', name: 'ConnectivitySummary', component: ConnectivityActivationPage, meta: { title: '线路总览', auths: ['connectivity:read'] } },
      { path: 'platform', name: 'ConnectivityPlatform', component: ConnectivityActivationPage, meta: { title: '控制平台注册', auths: ['connectivity:platform:read'] } },
      { path: 'activation', name: 'ConnectivityActivation', component: ConnectivityActivationPage, meta: { title: '激活状态', auths: ['connectivity:activation:read'] } },
      { path: 'nodes', name: 'ConnectivityNodes', component: ConnectivityNodesPage, meta: { title: '节点列表', auths: ['connectivity:nodes:read'] } },
      { path: 'tunnel', name: 'ConnectivityTunnel', component: ConnectivityAgentPage, meta: { title: 'Tunnel 状态', auths: ['connectivity:tunnel:read'] } },
      { path: 'outbound', name: 'ConnectivityOutbound', component: ConnectivityNodesPage, meta: { title: 'VLESS / REALITY', auths: ['connectivity:outbound:read'] } },
      { path: 'lines', name: 'ConnectivityLines', component: ConnectivityNodesPage, meta: { title: '多线路管理', auths: ['connectivity:lines:read'] } },
      { path: 'failover', name: 'ConnectivityFailover', component: ConnectivityNodesPage, meta: { title: '故障切换', auths: ['connectivity:failover:read'] } },
      { path: 'agent', name: 'ConnectivityAgent', component: ConnectivityAgentPage, meta: { title: 'Agent 同步状态', auths: ['connectivity:agent:read'] } },
    ],
  },
  {
    path: '/maintenance',
    name: 'Maintenance',
    component: Layout,
    redirect: '/maintenance/services',
    meta: { title: '运维', icon: 'maintenance', rank: 6 },
    children: [
      { path: 'monitor', name: 'MaintenanceMonitor', component: DashboardPage, meta: { title: '监控总览', auths: ['maintenance:read'] } },
      { path: 'metrics', name: 'MaintenanceMetrics', component: DashboardPage, meta: { title: '系统指标', auths: ['maintenance:metrics:read'] } },
      { path: 'services', name: 'MaintenanceServices', component: MaintenanceServicesPage, meta: { title: '服务状态', auths: ['maintenance:services:read'] } },
      { path: 'logs', name: 'MaintenanceLogs', component: MaintenanceLogsPage, meta: { title: '日志中心', auths: ['maintenance:logs:read'] } },
      { path: 'ssh', name: 'MaintenanceSsh', component: Placeholder, meta: { title: '远程 SSH', auths: ['maintenance:ssh:read'], hidden: true } },
      { path: 'dataplane', name: 'MaintenanceDataplane', component: MaintenanceDataplanePage, meta: { title: '配置应用 / 回滚', auths: ['maintenance:dataplane:read'] } },
      { path: 'upgrade', name: 'MaintenanceUpgrade', component: MaintenanceUpgradePage, meta: { title: '系统升级', auths: ['maintenance:upgrade:read'] } },
      { path: 'backup', name: 'MaintenanceBackup', component: Placeholder, meta: { title: '备份与恢复', auths: ['maintenance:backup:read'], hidden: true } },
      { path: 'diagnostics', name: 'MaintenanceDiagnostics', component: MaintenanceDiagnosticsPage, meta: { title: '诊断工具', auths: ['maintenance:diagnostics:read'] } },
      { path: 'settings', name: 'MaintenanceSettings', component: MaintenanceSettingsPage, meta: { title: '系统设置', auths: ['maintenance:settings:read'] } },
    ],
  },
]
