<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { Address, AddressKind, RuleAction } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'

const props = defineProps<{
  open: boolean
  model?: Address | null
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')

const form = reactive({
  name: '',
  desc: '',
  kind: 'subnet' as AddressKind,
  action: 'proxy' as RuleAction,
  cidr: '',
  start_ip: '',
  end_ip: '',
  domain: '',
  country_code: '',
})

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    const m = props.model
    form.name = m?.name ?? ''
    form.desc = m?.desc ?? ''
    form.kind = m?.kind ?? 'subnet'
    form.action = (m?.action as RuleAction) || 'proxy'
    form.cidr = m?.cidr ?? ''
    form.start_ip = m?.start_ip ?? ''
    form.end_ip = m?.end_ip ?? ''
    form.domain = m?.domain ?? ''
    form.country_code = m?.country_code ?? ''
  },
)

function payload(): Partial<Address> {
  const base: Partial<Address> = {
    name: form.name.trim(),
    desc: form.desc.trim(),
    kind: form.kind,
    action: form.action,
  }
  switch (form.kind) {
    case 'subnet':
      base.cidr = form.cidr.trim()
      break
    case 'range':
      base.start_ip = form.start_ip.trim()
      base.end_ip = form.end_ip.trim()
      break
    case 'fqdn':
      base.domain = form.domain.trim()
      break
    case 'geoip':
      base.country_code = form.country_code.trim().toUpperCase()
      break
  }
  return base
}

async function submit() {
  error.value = ''
  if (!form.name.trim()) {
    error.value = '名称必填'
    return
  }
  busy.value = true
  try {
    if (props.model?.id) {
      await objectsApi.updateAddress(props.model.id, payload())
    } else {
      await objectsApi.createAddress(payload())
    }
    emit('saved')
    emit('close')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div v-if="open" class="overlay" @click.self="emit('close')">
    <form class="card" @submit.prevent="submit">
      <h3>{{ model?.id ? '编辑地址对象' : '新建地址对象' }}</h3>

      <label>名称</label>
      <input v-model="form.name" maxlength="64" placeholder="例如 test-cn" />

      <label>类型</label>
      <select v-model="form.kind">
        <option value="subnet">网段 (CIDR)</option>
        <option value="range">IP 范围</option>
        <option value="fqdn">域名 (FQDN)</option>
        <option value="geoip">国家/地区 (GeoIP)</option>
      </select>

      <template v-if="form.kind === 'subnet'">
        <label>CIDR</label>
        <input v-model="form.cidr" placeholder="114.114.114.0/24" />
      </template>
      <template v-else-if="form.kind === 'range'">
        <label>起始 IP</label>
        <input v-model="form.start_ip" placeholder="10.0.0.1" />
        <label>结束 IP</label>
        <input v-model="form.end_ip" placeholder="10.0.0.254" />
      </template>
      <template v-else-if="form.kind === 'fqdn'">
        <label>域名</label>
        <input v-model="form.domain" placeholder="example.com" />
      </template>
      <template v-else>
        <label>国家/地区代码</label>
        <input v-model="form.country_code" maxlength="2" placeholder="CN" />
      </template>

      <label>匹配动作</label>
      <select v-model="form.action">
        <option value="proxy">走代理</option>
        <option value="direct">直连</option>
      </select>

      <label>备注（可选）</label>
      <input v-model="form.desc" />

      <p v-if="error" class="error">{{ error }}</p>

      <div class="actions">
        <button type="button" class="ghost" :disabled="busy" @click="emit('close')">取消</button>
        <button type="submit" :disabled="busy">{{ busy ? '保存中...' : '保存' }}</button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.overlay {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.45);
  display: grid;
  place-items: center;
  z-index: 50;
  padding: 20px;
}

.card {
  width: min(460px, 100%);
  max-height: 90vh;
  overflow: auto;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 16px;
  display: grid;
  gap: 8px;
}

h3 {
  margin: 0 0 4px;
  font-size: 16px;
}

label {
  font-size: 12px;
  color: var(--muted);
}

input,
select {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 7px 9px;
  background: #fff;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 6px;
}

button {
  border: 0;
  border-radius: 6px;
  padding: 8px 12px;
  color: #fff;
  background: var(--brand);
  cursor: pointer;
}

button.ghost {
  color: var(--brand);
  background: var(--brand-soft, #e8efff);
}

button:disabled {
  opacity: 0.6;
  cursor: default;
}

.error {
  margin: 0;
  color: var(--danger);
}
</style>
