<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { authApi } from '@/api/auth'
import { setToken } from '@/utils/auth'
import { errorMessage } from '@/utils/errors'

const route = useRoute()
const router = useRouter()

const checking = ref(true)
const adminExists = ref(true)
const password = ref('')
const confirmPassword = ref('')
const busy = ref(false)
const error = ref('')
const showPwd = ref(false)
const showConfirm = ref(false)
const capsLock = ref(false)

function checkCaps(e: KeyboardEvent) {
  if (typeof e.getModifierState === 'function') {
    capsLock.value = e.getModifierState('CapsLock')
  }
}

function redirectTarget(): string {
  return typeof route.query.redirect === 'string' ? route.query.redirect : '/overview/dashboard'
}

onMounted(async () => {
  try {
    const res = await authApi.status()
    adminExists.value = Boolean(res.data?.admin_exists)
  } catch {
    // Status endpoint unreachable — fall back to the login form.
    adminExists.value = true
  } finally {
    checking.value = false
    await nextTick()
    document.getElementById('password')?.focus()
  }
})

async function submit() {
  error.value = ''
  const pw = password.value
  if (!pw) {
    error.value = '请输入密码'
    return
  }
  if (!adminExists.value) {
    if (pw.length < 6) {
      error.value = '密码至少 6 位'
      return
    }
    if (pw !== confirmPassword.value) {
      error.value = '两次输入不一致'
      return
    }
  }
  busy.value = true
  try {
    if (!adminExists.value) {
      await authApi.changePassword('', pw)
      adminExists.value = true
    }
    const res = await authApi.login(pw)
    const token = res.data?.token
    if (!token) {
      error.value = '登录失败：未返回 token'
      return
    }
    setToken(token)
    await router.push(redirectTarget())
  } catch (err) {
    error.value = errorMessage(err, '登录失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <form class="card" @submit.prevent="submit">
      <h1>GFC Client 管理登录</h1>
      <p v-if="checking">正在检查设备状态...</p>
      <template v-else>
        <p v-if="!adminExists" class="hint">首次使用，请设置管理密码（至少 6 位）。</p>
        <p v-else class="hint">输入设备管理密码进入后台。</p>

        <label for="password">{{ adminExists ? '管理密码' : '设置密码' }}</label>
        <div class="pwd-row">
          <input
            id="password"
            v-model="password"
            :type="showPwd ? 'text' : 'password'"
            autocomplete="current-password"
            :disabled="busy"
            @keyup="checkCaps"
          />
          <button type="button" class="toggle" @click="showPwd = !showPwd" :disabled="busy">{{ showPwd ? '隐藏' : '显示' }}</button>
        </div>

        <template v-if="!adminExists">
          <label for="confirm">确认密码</label>
          <div class="pwd-row">
            <input
              id="confirm"
              v-model="confirmPassword"
              :type="showConfirm ? 'text' : 'password'"
              autocomplete="new-password"
              :disabled="busy"
              @keyup="checkCaps"
            />
            <button type="button" class="toggle" @click="showConfirm = !showConfirm" :disabled="busy">{{ showConfirm ? '隐藏' : '显示' }}</button>
          </div>
        </template>

        <div v-if="capsLock" class="caps">大写锁定已开启</div>
        <div v-if="error" class="error">{{ error }}</div>
        <button type="submit" :disabled="busy">
          {{ busy ? '请稍候...' : (adminExists ? '登录' : '设置密码并登录') }}
        </button>
      </template>
    </form>
  </div>
</template>

<style scoped>
.login-wrap {
  height: 100%;
  display: grid;
  place-items: center;
  padding: 24px;
}

.card {
  width: min(440px, 100%);
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 20px;
  display: grid;
  gap: 10px;
}

h1 {
  margin: 0;
  font-size: 20px;
}

p {
  margin: 0 0 8px;
  color: var(--muted);
}

.hint {
  margin: 0;
}

label {
  font-size: 13px;
  color: var(--muted);
}

input {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 10px;
  width: 100%;
}

.pwd-row {
  position: relative;
  display: flex;
  align-items: center;
}

.pwd-row input {
  padding-right: 52px;
}

.toggle {
  position: absolute;
  right: 6px;
  border: 0;
  background: transparent;
  color: var(--brand);
  font-size: 12px;
  cursor: pointer;
  padding: 4px 6px;
  margin: 0;
}

.toggle:disabled {
  opacity: 0.5;
  cursor: default;
}

.caps {
  color: #b45309;
  font-size: 12px;
  margin-top: -4px;
}

button {
  margin-top: 6px;
  border: 0;
  border-radius: 8px;
  color: white;
  background: var(--brand);
  padding: 9px 12px;
  cursor: pointer;
}

button:disabled {
  opacity: 0.6;
  cursor: default;
}

.error {
  color: var(--danger);
}
</style>
