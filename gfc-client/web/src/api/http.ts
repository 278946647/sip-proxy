import axios from 'axios'
import type { AxiosRequestConfig } from 'axios'
import { getToken, removeToken } from '@/utils/auth'
import type { ApiResponse } from './types/common'

const http = axios.create({
  baseURL: '/api/v1',
  timeout: 12000,
})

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
      if (typeof window !== 'undefined' && !window.location.pathname.startsWith('/login')) {
        window.location.assign('/login')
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

export async function put<T>(url: string, data?: unknown) {
  return http.put<never, ApiResponse<T>>(url, data)
}

export async function del<T>(url: string) {
  return http.delete<never, ApiResponse<T>>(url)
}
