import axios from 'axios'
import type { AxiosRequestConfig } from 'axios'
import { getToken, removeToken } from '@/utils/auth'
import type { ApiResponse } from './types/common'

const http = axios.create({
  // 与 vite base 保持一致：'./' base 下解析为相对当前文档的 api/v1，
  // 盒子直连与 /remote/{id}/web/ 前缀代理都可用。
  baseURL: `${import.meta.env.BASE_URL}api/v1`,
  timeout: 12000,
})

export const API_BASE = `${import.meta.env.BASE_URL}api/v1`

http.interceptors.request.use((config) => {
  const token = getToken()
  if (token) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

http.interceptors.response.use(
  (response) => response.data,
  (error) => {
    // Expired/invalid JWT → drop it and bounce to the login page.
    if (error?.response?.status === 401) {
      removeToken()
      if (typeof window !== 'undefined' && !window.location.hash.startsWith('#/login')) {
        window.location.hash = '#/login'
      }
    }
    return Promise.reject(error)
  },
)

export async function get<T>(url: string, params?: Record<string, unknown>) {
  return http.get<never, ApiResponse<T>>(url, { params })
}

export async function getBlob(url: string, params?: Record<string, unknown>) {
  return http.get<never, Blob>(url, { params, responseType: 'blob' })
}

export async function post<T>(url: string, data?: unknown, config?: AxiosRequestConfig) {
  return http.post<never, ApiResponse<T>>(url, data, config)
}

export async function put<T>(url: string, data?: unknown, config?: AxiosRequestConfig) {
  return http.put<never, ApiResponse<T>>(url, data, config)
}

export async function del<T>(url: string) {
  return http.delete<never, ApiResponse<T>>(url)
}
