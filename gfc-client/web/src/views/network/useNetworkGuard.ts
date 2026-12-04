import { computed, onMounted, onUnmounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asRecord, textValue } from '@/utils/data'

/**
 * 网络变更防回滚守护（接口 / 设备共用）：
 * 加载 UCI 配置、展示待确认横幅倒计时、确认 / 回滚。
 * 页面自行决定轮询节奏，调用 loadUci() 即可。
 */
export function useNetworkGuard() {
  const uci = ref<Record<string, unknown>>({})
  const guardBusy = ref(false)
  const message = ref('')
  const error = ref('')
  const now = ref(Date.now())

  const pending = computed(() => {
    // 注意：不能用 textValue 判空——undefined 会返回占位符 "-"（真值），导致横幅常显。
    const raw = uci.value.pending_iface
    if (!raw) return null
    const p = asRecord(raw)
    if (!p.token) return null
    return {
      token: textValue(p.token),
      name: textValue(p.name),
      summary: textValue(p.summary),
      expiresAt: textValue(p.expires_at),
    }
  })

  const hasPending = computed(() => pending.value !== null)

  const pendingLeft = computed(() => {
    if (!pending.value) return 0
    const exp = new Date(pending.value.expiresAt).getTime()
    const left = Math.floor((exp - now.value) / 1000)
    return left > 0 ? left : 0
  })

  async function loadUci() {
    const res = await networkApi.uci()
    if (res.ok) uci.value = res.data
    return res
  }

  async function confirm() {
    if (!pending.value) return
    guardBusy.value = true
    try {
      const res = await networkApi.confirmIface(pending.value.token)
      message.value = res.ok ? '网络变更已确认。' : (res.error?.message ?? '确认失败')
      await loadUci()
    } catch (err) {
      error.value = String(err)
    } finally {
      guardBusy.value = false
    }
  }

  async function rollback() {
    if (!pending.value) return
    guardBusy.value = true
    try {
      const res = await networkApi.rollbackIface()
      message.value = res.ok ? '已回滚到变更前的配置。' : (res.error?.message ?? '回滚失败')
      await loadUci()
    } catch (err) {
      error.value = String(err)
    } finally {
      guardBusy.value = false
    }
  }

  let timer: number | undefined
  onMounted(() => { timer = window.setInterval(() => { now.value = Date.now() }, 1000) })
  onUnmounted(() => { if (timer) window.clearInterval(timer) })

  return { uci, pending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback }
}
