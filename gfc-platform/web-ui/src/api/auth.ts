import { apiGet } from "./client";

export type UserPermissions = {
  actions: string[];
  menus: string[];
  canRemoteAccess: boolean;
  canDeleteStructural: boolean;
  canWriteTrafficBilling: boolean;
};

export type AuthUser = {
  id: number;
  username: string;
  role: string;
  isActive: boolean;
  createdAt: string;
  mustChangePassword?: boolean;
  permissions?: UserPermissions;
};

const TOKEN_KEY = "gfc_token";
const USER_KEY = "gfc_user";

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

export function getUser(): AuthUser | null {
  const raw = localStorage.getItem(USER_KEY);
  if (!raw) return null;
  try {
    return JSON.parse(raw) as AuthUser;
  } catch {
    return null;
  }
}

export function setAuth(token: string, user: AuthUser) {
  localStorage.setItem(TOKEN_KEY, token);
  localStorage.setItem(USER_KEY, JSON.stringify(user));
}

export function clearAuth() {
  localStorage.removeItem(TOKEN_KEY);
  localStorage.removeItem(USER_KEY);
}

/**
 * 应用加载时刷新当前用户的权限信息（覆盖 localStorage 中登录时缓存的旧数据）。
 * 后端菜单/动作权限变更后，用户刷新页面即可生效，无需重新登录。
 * 未登录或 token 失效返回 null（client 会自动清登录态并跳登录页）。
 */
export async function refreshCurrentUser(): Promise<AuthUser | null> {
  if (!getToken()) return null;
  try {
    const raw = await apiGet<Record<string, unknown>>("/auth/me");
    const user = mapUser(raw);
    localStorage.setItem(USER_KEY, JSON.stringify(user));
    return user;
  } catch {
    return null;
  }
}

export function mapUser(
  raw: Record<string, unknown>,
  mustChangePassword = false
): AuthUser {
  const perms = raw.permissions as Record<string, unknown> | undefined;
  return {
    id: raw.id as number,
    username: raw.username as string,
    role: raw.role as string,
    isActive: raw.is_active as boolean,
    createdAt: raw.created_at as string,
    mustChangePassword,
    permissions: perms
      ? {
          actions: (perms.actions as string[]) ?? [],
          menus: (perms.menus as string[]) ?? [],
          canRemoteAccess: Boolean(perms.can_remote_access),
          canDeleteStructural: Boolean(perms.can_delete_structural),
          canWriteTrafficBilling: Boolean(perms.can_write_traffic_billing),
        }
      : undefined,
  };
}
