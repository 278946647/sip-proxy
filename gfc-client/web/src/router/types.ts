export interface AppRouteMeta {
  title: string
  icon?: string
  rank?: number
  auths?: string[]
  hidden?: boolean
  /** 详情/下沉页命中时，侧边栏高亮指定的菜单路径 */
  activeMenu?: string
  keepAlive?: boolean
}

export interface AppRouteRecord {
  path: string
  name?: string
  redirect?: string
  component?: unknown
  children?: AppRouteRecord[]
  meta: AppRouteMeta
}

export interface MenuItem {
  path: string
  name?: string | symbol | null
  title: string
  icon?: string
  children?: MenuItem[]
}
