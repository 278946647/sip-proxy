/** Extract a human-readable message from an axios error / API failure. */
export function errorMessage(err: unknown, fallback = '操作失败'): string {
  const e = err as {
    response?: { data?: { error?: { message?: string } } }
    message?: string
  }
  return e?.response?.data?.error?.message || e?.message || fallback
}
