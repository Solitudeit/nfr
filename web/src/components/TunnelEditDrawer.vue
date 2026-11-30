<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NDrawer,
  NDrawerContent,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NSwitch,
  useMessage,
} from 'naive-ui'
import { APIError, apiRequest } from '@/api/client'
import { useDashboardStore } from '@/stores/dashboard'
import type { AllocateResponse, PortConflict, Tunnel } from '@/types/api'
import { MAX_PORT_RANGE_SPAN, isPortRangeTunnel, parsePortRangeText } from '@/utils/format'

const props = defineProps<{
  show: boolean
  tunnel: Tunnel | null
}>()

const emit = defineEmits<{
  'update:show': [val: boolean]
  saved: [tunnel: Tunnel]
}>()

const message = useMessage()
const dashStore = useDashboardStore()
const portPool = computed<[number, number]>(() => {
  const pr = dashStore.settings?.port_range || dashStore.info?.port_range
  if (pr && pr[0] > 0 && pr[1] >= pr[0]) return [pr[0], pr[1]]
  return [20000, 29999]
})
const saving = ref(false)
const allocating = ref(false)
const leaseID = ref('')
const leasedStart = ref<number | null>(null)
const leasedEnd = ref<number | null>(null)
const portMode = ref<'single' | 'range'>('single')
const localRangeTouched = ref(false)
const conflictState = ref<{
  message: string
  conflicts: PortConflict[]
  suggestedStart?: number
  suggestedEnd?: number
} | null>(null)

const form = reactive({
  name: '',
  type: 'tcp',
  transport: 'tcp' as 'tcp' | 'quic',
  local_host: '127.0.0.1',
  local_port: 8080 as number | null,
  local_range: '',
  remote_port: 0 as number | null,
  remote_range: '',
  hosts: '',
  bandwidth_kb: 0,
  quota_mb: 0,
  enabled: true,
})

const drawerWidth = computed(() => {
  if (typeof window === 'undefined') return 440
  return window.innerWidth < 640 ? '100%' : 440
})

function splitLocalAddr(raw: string): { host: string; port: number } {
  const s = (raw || '').trim()
  const v6 = s.match(/^\[([^\]]+)\]:(\d+)$/)
  if (v6) {
    const p = Number(v6[2])
    return { host: v6[1], port: Number.isFinite(p) && p > 0 ? p : 8080 }
  }
  const idx = s.lastIndexOf(':')
  if (idx > 0) {
    const p = Number(s.slice(idx + 1))
    return { host: s.slice(0, idx), port: Number.isFinite(p) && p > 0 ? p : 8080 }
  }
  return { host: s, port: 8080 }
}

function joinLocalAddr(hostRaw: string, port: number): string {
  const host = hostRaw.trim().replace(/^\[|\]$/g, '')
  return host.includes(':') ? `[${host}]:${port}` : `${host}:${port}`
}

const drawerSessionKey = computed(() => (props.show && props.tunnel?.id ? props.tunnel.id : ''))

function clearLease() {
  leaseID.value = ''
  leasedStart.value = null
  leasedEnd.value = null
}

watch(
  drawerSessionKey,
  (id) => {
    const t = props.tunnel
    if (!id || !t) return
    form.name = t.name
    form.type = t.type
    form.transport = t.transport === 'quic' ? 'quic' : 'tcp'
    const parsed = splitLocalAddr(t.local)
    form.local_host = parsed.host
    form.local_port = parsed.port
    form.remote_port = t.remote_port || null
    form.hosts = (t.hosts || []).join(', ')
    form.bandwidth_kb = t.bandwidth_kb || 0
    form.quota_mb = t.quota_mb || 0
    form.enabled = t.enabled
    if (isPortRangeTunnel(t)) {
      portMode.value = 'range'
      const span = (t.remote_port_end as number) - t.remote_port
      form.remote_range = `${t.remote_port}-${t.remote_port_end}`
      form.local_range = `${parsed.port}-${parsed.port + span}`
      localRangeTouched.value = parsed.port !== t.remote_port
    } else {
      portMode.value = 'single'
      form.remote_range = ''
      form.local_range = ''
      localRangeTouched.value = false
    }
    clearLease()
    conflictState.value = null
  },
  { immediate: true }
)

watch(
  () => form.remote_port,
  (val) => {
    conflictState.value = null
    if (leaseID.value && val !== leasedStart.value) {
      clearLease()
    }
  }
)

watch(
  () => form.remote_range,
  (val) => {
    conflictState.value = null
    const rr = parsePortRangeText(val)
    if (!rr.error) {
      if (
        leaseID.value &&
        leasedStart.value !== null &&
        leasedEnd.value !== null &&
        (rr.end < leasedStart.value || rr.start > leasedEnd.value)
      ) {
        clearLease()
      }
      if (!localRangeTouched.value) {
        form.local_range = `${rr.start}-${rr.end}`
      }
    } else {
      clearLease()
    }
  }
)

function handleLocalRangeInput(val: string) {
  form.local_range = val
  const lr = parsePortRangeText(val)
  const rr = parsePortRangeText(form.remote_range)
  if (!val.trim() || (!rr.error && val.trim() === `${rr.start}-${rr.end}`)) {
    localRangeTouched.value = false
    return
  }
  localRangeTouched.value = true
  // Keep remote span in sync with local span when user edits local port count
  // (only if the resulting end stays within the server's configured port pool).
  if (!lr.error && !rr.error && rr.count !== lr.count) {
    const nextEnd = rr.start + lr.count - 1
    const [lo, hi] = portPool.value
    if (rr.start >= lo && nextEnd <= hi) {
      form.remote_range = `${rr.start}-${nextEnd}`
    }
  }
}

function parseLocalStart(raw: string, span: number): { start: number; error?: string } {
  const s = (raw || '').trim()
  if (!s) return { start: 0, error: '请填写本地起始端口或端口范围' }
  const single = s.match(/^(\d+)$/)
  if (single) {
    const start = Number(single[1])
    if (start < 1 || start + span > 65535) {
      return { start: 0, error: '本地端口范围超出 1–65535' }
    }
    return { start }
  }
  const m = s.match(/^(\d+)\s*[-~～—:]\s*(\d+)$/)
  if (!m) return { start: 0, error: '本地端口范围格式应为「起始-结束」或起始端口' }
  const start = Number(m[1])
  const end = Number(m[2])
  if (start < 1 || end > 65535 || end <= start) {
    return { start: 0, error: '本地端口范围无效' }
  }
  if (end - start !== span) {
    return { start: 0, error: `本地端口数量（${end - start + 1}）需与远程端口数量（${span + 1}）一致` }
  }
  return { start }
}

async function handleAllocate() {
  if (!props.tunnel) return
  allocating.value = true
  conflictState.value = null
  try {
    const body: Record<string, unknown> = {
      tunnel_id: props.tunnel.id,
      network: form.type === 'udp' ? 'udp' : 'tcp',
    }
    if (portMode.value === 'range') {
      const lr = parsePortRangeText(form.local_range)
      const rr = parsePortRangeText(form.remote_range)
      const cnt = (!lr.error ? lr.count : 0) || (!rr.error ? rr.count : 10)
      body.count = Math.min(MAX_PORT_RANGE_SPAN, Math.max(2, cnt))
    }
    const res = await apiRequest<AllocateResponse>('/ports/allocate', {
      method: 'POST',
      body,
    })
    leaseID.value = res.lease_id
    leasedStart.value = res.port
    leasedEnd.value = res.port_end && res.port_end > res.port ? res.port_end : res.port
    if (portMode.value === 'range') {
      const end = res.port_end && res.port_end > res.port ? res.port_end : res.port
      form.remote_range = `${res.port}-${end}`
      if (!localRangeTouched.value) {
        form.local_range = `${res.port}-${end}`
      }
      message.success(`已分配空闲端口段 ${res.port}-${end}`)
    } else {
      form.remote_port = res.port
      message.success(`已分配空闲端口 ${res.port}`)
    }
  } catch (err) {
    message.error(err instanceof Error ? err.message : '获取空闲端口失败')
  } finally {
    allocating.value = false
  }
}

function applySuggested() {
  const c = conflictState.value
  if (!c || !c.suggestedStart) return
  if (portMode.value === 'range' && c.suggestedEnd && c.suggestedEnd > c.suggestedStart) {
    form.remote_range = `${c.suggestedStart}-${c.suggestedEnd}`
    if (!localRangeTouched.value) {
      form.local_range = `${c.suggestedStart}-${c.suggestedEnd}`
    }
  } else {
    form.remote_port = c.suggestedStart
  }
  clearLease()
  conflictState.value = null
}

async function handleSave() {
  if (!props.tunnel) return
  if (document.activeElement instanceof HTMLElement) {
    document.activeElement.blur()
  }
  await nextTick()

  if (!form.name.trim()) {
    message.warning('请填写隧道名称')
    return
  }
  if (!form.local_host.trim()) {
    message.warning('请填写本地地址')
    return
  }

  let remotePort = 0
  let remotePortEnd = 0
  let localPort = 0
  let useLease: string | undefined

  if (form.type !== 'http' && portMode.value === 'range') {
    const rr = parsePortRangeText(form.remote_range)
    if (rr.error) {
      message.warning(rr.error)
      return
    }
    const lr = parseLocalStart(form.local_range || `${rr.start}-${rr.end}`, rr.end - rr.start)
    if (lr.error) {
      message.warning(lr.error)
      return
    }
    remotePort = rr.start
    remotePortEnd = rr.end
    localPort = lr.start
    if (
      leaseID.value &&
      leasedStart.value !== null &&
      leasedEnd.value !== null &&
      !(rr.end < leasedStart.value || rr.start > leasedEnd.value)
    ) {
      useLease = leaseID.value
    }
  } else {
    if (!form.local_port || form.local_port < 1 || form.local_port > 65535) {
      message.warning('请填写完整的本地端口（1–65535）')
      return
    }
    localPort = form.local_port
    remotePort = form.remote_port && form.remote_port > 0 ? form.remote_port : 0
    remotePortEnd = 0
    if (leaseID.value && remotePort === leasedStart.value && leasedEnd.value === leasedStart.value) {
      useLease = leaseID.value
    }
  }

  saving.value = true
  conflictState.value = null
  try {
    const hosts = form.hosts
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean)

    const res = await apiRequest<{ tunnel: Tunnel }>(
      `/tunnels/${encodeURIComponent(props.tunnel.id)}`,
      {
        method: 'PATCH',
        body: {
          name: form.name.trim(),
          node_id: props.tunnel.node_id || '',
          type: form.type,
          transport: form.transport,
          local: joinLocalAddr(form.local_host, localPort),
          remote_port: remotePort,
          remote_port_end: remotePortEnd,
          clear_remote_port: remotePort === 0,
          hosts: form.type === 'http' ? hosts : [],
          bandwidth_kb: form.bandwidth_kb || 0,
          quota_mb: form.quota_mb || 0,
          enabled: form.enabled,
          lease_id: useLease,
        },
      }
    )
    message.success('隧道配置已更新')
    if (res?.tunnel) {
      emit('saved', res.tunnel)
    }
    emit('update:show', false)
  } catch (err) {
    if (err instanceof APIError && err.conflicts && err.conflicts.length > 0) {
      conflictState.value = {
        message: err.message,
        conflicts: err.conflicts,
        suggestedStart: err.suggestedStart,
        suggestedEnd: err.suggestedEnd,
      }
    }
    message.error(err instanceof Error ? err.message : '保存失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NDrawer
    :show="show"
    :width="drawerWidth"
    placement="right"
    @update:show="emit('update:show', $event)"
  >
    <NDrawerContent title="编辑隧道" closable>
      <NForm label-placement="top" class="edit-form">
        <NFormItem label="隧道名称 *">
          <NInput v-model:value="form.name" placeholder="如 web、ssh" />
        </NFormItem>

        <NFormItem v-if="form.type !== 'http'" label="穿透模式">
          <NRadioGroup v-model:value="portMode" size="small" class="mode-group">
            <NRadioButton value="single">普通单端口</NRadioButton>
            <NRadioButton value="range">端口范围（上限 {{ MAX_PORT_RANGE_SPAN }}）</NRadioButton>
          </NRadioGroup>
        </NFormItem>

        <template v-if="form.type !== 'http' && portMode === 'range'">
          <div class="pair-row">
            <NFormItem label="本地地址 *">
              <NInput v-model:value="form.local_host" placeholder="127.0.0.1" />
            </NFormItem>
            <NFormItem label="本地端口范围 *">
              <NInput
                :value="form.local_range"
                placeholder="如 2333-2360"
                class="nfr-mono"
                @update:value="handleLocalRangeInput"
              />
            </NFormItem>
          </div>

          <NFormItem :label="`远程端口范围 *（端口池 ${portPool[0]}–${portPool[1]}）`">
            <div class="port-row">
              <NInput
                v-model:value="form.remote_range"
                :placeholder="`端口池 ${portPool[0]}–${portPool[1]}`"
                class="port-input nfr-mono"
              />
              <NButton secondary :loading="allocating" @click="handleAllocate">
                获取空闲端口段
              </NButton>
            </div>
          </NFormItem>
        </template>

        <template v-else>
          <div class="pair-row">
            <NFormItem label="本地地址 *">
              <NInput v-model:value="form.local_host" placeholder="127.0.0.1" />
            </NFormItem>
            <NFormItem label="本地端口 *">
              <NInputNumber
                v-model:value="form.local_port"
                :min="1"
                :max="65535"
                :update-value-on-input="true"
                class="full-w"
              />
            </NFormItem>
          </div>

          <NFormItem v-if="form.type === 'http'" label="绑定域名（多个用逗号分隔）">
            <NInput v-model:value="form.hosts" placeholder="可选，如 app.example.com" />
          </NFormItem>

          <NFormItem label="远程端口">
            <div class="port-row">
              <NInputNumber
                v-model:value="form.remote_port"
                :min="0"
                :max="65535"
                :update-value-on-input="true"
                placeholder="自动分配"
                class="port-input"
              />
              <NButton secondary :loading="allocating" @click="handleAllocate">获取空闲端口</NButton>
            </div>
          </NFormItem>
        </template>

        <NAlert
          v-if="conflictState"
          type="error"
          :bordered="false"
          class="conflict-box"
          title="端口冲突"
        >
          <div class="conflict-text">{{ conflictState.message }}</div>
          <div v-if="conflictState.suggestedStart" class="conflict-btn-row">
            <NButton size="tiny" type="primary" @click="applySuggested">
              改用空闲{{ conflictState.suggestedEnd && conflictState.suggestedEnd > conflictState.suggestedStart
                ? `段 ${conflictState.suggestedStart}-${conflictState.suggestedEnd}`
                : `端口 ${conflictState.suggestedStart}` }}
            </NButton>
          </div>
        </NAlert>

        <div class="pair-row">
          <NFormItem label="带宽限速 (KB/s)">
            <NInputNumber
              v-model:value="form.bandwidth_kb"
              :min="0"
              :update-value-on-input="true"
              class="full-w"
            />
          </NFormItem>
          <NFormItem label="月配额 (MB)">
            <NInputNumber
              v-model:value="form.quota_mb"
              :min="0"
              :update-value-on-input="true"
              class="full-w"
            />
          </NFormItem>
        </div>

        <NFormItem label="传输协议">
          <NRadioGroup v-model:value="form.transport" size="small" class="mode-group">
            <NRadioButton value="tcp">TCP（默认）</NRadioButton>
            <NRadioButton value="quic">QUIC</NRadioButton>
          </NRadioGroup>
        </NFormItem>

        <NFormItem label="启用隧道">
          <NSwitch v-model:value="form.enabled" />
        </NFormItem>
      </NForm>

      <template #footer>
        <NSpace justify="end">
          <NButton @click="emit('update:show', false)">取消</NButton>
          <NButton type="primary" :loading="saving" @click="handleSave">保存修改</NButton>
        </NSpace>
      </template>
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.pair-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.full-w {
  width: 100%;
}

.mode-group {
  display: flex;
  width: 100%;
}

.mode-group :deep(.n-radio-button) {
  flex: 1;
  text-align: center;
}

.range-col {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.count-input {
  width: 82px;
}

.port-row {
  display: flex;
  gap: 8px;
  width: 100%;
  flex-wrap: wrap;
}

.port-input {
  flex: 1 1 140px;
}

.conflict-box {
  margin-bottom: 12px;
}

.conflict-text {
  font-size: 12.5px;
  margin-bottom: 6px;
}

.conflict-btn-row {
  margin-top: 4px;
}

@media (max-width: 420px) {
  .pair-row {
    grid-template-columns: 1fr;
  }
}
</style>
