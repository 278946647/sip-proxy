import type { Pinia } from 'pinia'
import { getToken, removeToken, setToken } from '@/utils/auth'
import { get, post } from './http'
import { useUserStore } from '@/store/modules/user'

export interface AuthStatus {
  admin_exists: boolean
}

export const authApi = {
  isLoggedIn: () => Boolean(getToken()),
  loginByToken: async (token: string, pinia: Pinia) => {
    setToken(token)
    const userStore = useUserStore(pinia)
    await userStore.bootstrap()
  },
  logout: (pinia: Pinia) => {
    removeToken()
    useUserStore(pinia).reset()
  },
  /** Public endpoint — reports whether an admin password has been set. */
  status: () => get<AuthStatus>('/auth/status'),
  /** Password login → JWT. */
  login: (password: string) => post<{ token: string }>('/auth/login', { password }),
  /** Change password. Passing an empty `current` is the first-time setup path. */
  changePassword: (current: string, next: string) =>
    post<{ ok: boolean }>('/auth/change-password', { current, new: next }),
}
