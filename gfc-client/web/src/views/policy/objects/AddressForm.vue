<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { Address, AddressKind, RuleAction } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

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
  <AppModal
    :open="open"
    :title="model?.id ? '编辑地址对象' : '新建地址对象'"
    @close="emit('close')"
  >
    <form class="app-form" @submit.prevent="submit">
      <AppField label="名称" required>
        <input v-model="form.name" maxlength="64" placeholder="例如 test-cn" />
      </AppField>

      <AppField label="类型">
        <select v-model="form.kind">
          <option value="subnet">网段 (CIDR)</option>
          <option value="range">IP 范围</option>
          <option value="fqdn">域名 (FQDN)</option>
          <option value="geoip">国家/地区 (GeoIP)</option>
        </select>
      </AppField>

      <AppField v-if="form.kind === 'subnet'" label="CIDR">
        <input v-model="form.cidr" placeholder="114.114.114.0/24" />
      </AppField>
      <template v-else-if="form.kind === 'range'">
        <AppField label="起始 IP">
          <input v-model="form.start_ip" placeholder="10.0.0.1" />
        </AppField>
        <AppField label="结束 IP">
          <input v-model="form.end_ip" placeholder="10.0.0.254" />
        </AppField>
      </template>
      <AppField v-else-if="form.kind === 'fqdn'" label="域名">
        <input v-model="form.domain" placeholder="example.com" />
      </AppField>
      <AppField v-else label="国家/地区代码">
        <input v-model="form.country_code" maxlength="2" placeholder="CN" />
      </AppField>

      <AppField label="匹配动作">
        <select v-model="form.action">
          <option value="proxy">走代理</option>
          <option value="direct">直连</option>
        </select>
      </AppField>

      <AppField label="备注（可选）">
        <input v-model="form.desc" />
      </AppField>

      <p v-if="error" class="form-error">{{ error }}</p>

      <div class="app-form-actions">
        <AppButton variant="ghost" :disabled="busy" @click="emit('close')">取消</AppButton>
        <AppButton type="submit" :loading="busy">{{ busy ? '保存中…' : '保存' }}</AppButton>
      </div>
    </form>
  </AppModal>
</template>
