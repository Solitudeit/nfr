<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  NAlert,
  NButton,
  NCollapse,
  NCollapseItem,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NInputNumber,
  NRadioButton,
  NRadioGroup,
  NResult,
  NSpace,
  NTag,
  useMessage,
} from 'naive-ui'
import {
  CheckmarkCircleOutline,
  DocumentTextOutline,
  LayersOutline,
  LinkOutline,
  RefreshOutline,
  SwapHorizontalOutline,
  WarningOutline,
} from '@vicons/ionicons5'
import { APIError, apiRequest } from '@/api/client'
import { useDashboardStore } from '@/stores/dashboard'
import type { AllocateResponse, PortConflict, Tunnel } from '@/types/api'
import {
  MAX_PORT_RANGE_SPAN,
  isPortRangeTunnel,
  parsePortRangeText,
  tunnelLocalDisplay,
  tunnelPortCount,
  tunnelPublicAddress,
} from '@/utils/format'
import TunnelConfigModal from '@/components/TunnelConfigModal.vue'

const router = useRouter()
const message = useMessage()
const dashStore = useDashboardStore()

const mode = ref<'single' | 'range'>('single')

const form = reactive({
  name: '',
  local_host: '',
  local_port: null as number | null,
  local_range: '',
  type: 'tcp' as 'tcp' | 'udp' | 'http',
  transport: 'tcp' as 'tcp' | 'quic',
  remote_port: null as number | null,
  remote_range: '',
  primary_host: '',
  bandwidth_kb: null as number | null,
  quota_mb: null as number | null,
})

const localRangeTouched = ref(false)
const remoteRangeTouched = ref(false)
const errors = reactive<Record<string, string>>({})
const leaseID = ref('')
const leasedStart = ref<number | null>(null)
const leasedEnd = ref<number | null>(null)
const allocating = ref(false)
const submitting = ref(false)

const conflictState = ref<{
  message: string
  conflicts: PortConflict[]
  suggestedStart?: number
  suggestedEnd?: number
} | null>(null)

const createdTunnel = ref<Tunnel | null>(null)
const configModalOpen = ref(false)

const serverDomain = computed(() => (dashStore.settings?.domain || '').trim())
const portPool = computed<[number, number]>(() => {
  const pr = dashStore.settings?.port_range || dashStore.info?.port_range
  if (pr && pr[0] > 0 && pr[1] >= pr[0]) return [pr[0], pr[1]]
  return [20000, 29999]
})
const portPoolLabel = computed(() => `${portPool.value[0]}–${portPool.value[1]}`)

function inPortPool(start: number, end: number): boolean {
  const [lo, hi] = portPool.value
  return start >= lo && end <= hi
}

const httpUsesDomain = computed(
  () => mode.value === 'single' && form.type === 'http' && Boolean(serverDomain.value || form.primary_host.trim())
)

const parsedLocalRange = computed(() => {
  if (mode.value !== 'range') return null
  if (!form.local_range.trim()) return null
  return parsePortRangeText(form.local_range)
})

const parsedRemoteRange = computed(() => {
  if (mode.value !== 'range') return null
  if (!form.remote_range.trim()) return null
  return parsePortRangeText(form.remote_range)
})

function parseLocalRangeStart(raw: string, expectedSpan: number): {
  start: number
  end: number
  error?: string
} {
  const s = (raw || '').trim()
  if (!s) {
    return { start: 0, end: 0, error: '请填写本地端口范围（或起始端口），留空时会自动跟随远程端口' }
  }
  const singleMatch = s.match(/^(\d+)$/)
  if (singleMatch) {
    const start = Number(singleMatch[1])
    if (!Number.isInteger(start) || start < 1 || start > 65535) {
      return { start: 0, end: 0, error: '本地起始端口必须在 1–65535 之间' }
    }
    const end = start + Math.max(0, expectedSpan)
    if (end > 65535) {
      return { start, end, error: `按 ${expectedSpan + 1} 个端口推算，本地结束端口 ${end} 超过 65535` }
    }
    return { start, end }
  }
  const rangeMatch = s.match(/^(\d+)\s*[-~～—:]\s*(\d+)$/)
  if (!rangeMatch) {
    return { start: 0, end: 0, error: '格式应为「起始-结束」（如 2333-2360）或仅填起始端口（如 2333）' }
  }
  const start = Number(rangeMatch[1])
  const end = Number(rangeMatch[2])
  if (!Number.isInteger(start) || !Number.isInteger(end) || start < 1 || start > 65535 || end < 1 || end > 65535) {
    return { start: 0, end: 0, error: '本地端口必须在 1–65535 之间' }
  }
  if (end <= start) {
    return { start, end, error: '本地结束端口必须大于起始端口' }
  }
  if (expectedSpan > 0 && end - start !== expectedSpan) {
    return {
      start,
      end,
      error: `本地端口数量（${end - start + 1} 个）需与远程端口数量（${expectedSpan + 1} 个）一致，建议改为 ${start}-${start + expectedSpan}`,
    }
  }
  if (start + Math.max(0, expectedSpan) > 65535) {
    return { start, end, error: '本地端口范围超出 65535 上限' }
  }
  return { start, end }
}

const rangeMappingPreview = computed(() => {
  if (mode.value !== 'range') return ''
  const rr = parsedRemoteRange.value
  if (!rr || rr.error) return ''
  const span = rr.end - rr.start
  const lr = parseLocalRangeStart(form.local_range, span)
  if (lr.error) return ''
  const host = form.local_host.trim() || '127.0.0.1'
  const hostDisp = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host
  return `公网 :${rr.start}-${rr.end} → 本地 ${hostDisp}:${lr.start}-${lr.end}（共 ${rr.count} 个端口，1:1 顺序映射）`
})

function clearLease() {
  leaseID.value = ''
  leasedStart.value = null
  leasedEnd.value = null
}

function clearConflict() {
  conflictState.value = null
}

watch(mode, (next) => {
  clearLease()
  clearConflict()
  localRangeTouched.value = false
  remoteRangeTouched.value = false
  for (const k of Object.keys(errors)) delete errors[k]
  if (next === 'range' && form.type === 'http') {
    form.type = 'tcp'
  }
})

watch(
  () => form.type,
  (next, prev) => {
    clearConflict()
    if ((next === 'udp') !== (prev === 'udp')) {
      clearLease()
    }
    if (next === 'http' && serverDomain.value && !form.remote_port) {
      form.remote_port = null
      clearLease()
    }
  }
)

watch(
  () => form.remote_port,
  (val) => {
    clearConflict()
    if (leaseID.value && val !== leasedStart.value) {
      clearLease()
    }
  }
)

function handleLocalRangeInput(val: string) {
  form.local_range = val
  clearConflict()
  const trimmed = val.trim()
  if (!trimmed) {
    localRangeTouched.value = false
    if (!remoteRangeTouched.value) {
      form.remote_range = ''
      clearLease()
    }
    return
  }
  localRangeTouched.value = true
  const parsed = parsePortRangeText(trimmed)
  if (!parsed.error) {
    delete errors.local_range
    if (!remoteRangeTouched.value) {
      if (inPortPool(parsed.start, parsed.end)) {
        form.remote_range = `${parsed.start}-${parsed.end}`
        delete errors.remote_range
      } else {
        // Local port lies outside server's port pool: never auto-fill an illegal
        // remote range; let the user click "获取空闲端口段" or enter a valid pool range.
        form.remote_range = ''
      }
      clearLease()
    } else {
      // If user already had a remote range inside the port pool with a different
      // span, auto-adjust remote end to match local span (staying inside port pool).
      const curR = parsePortRangeText(form.remote_range)
      if (!curR.error && curR.count !== parsed.count) {
        const nextEnd = curR.start + parsed.count - 1
        if (inPortPool(curR.start, nextEnd)) {
          form.remote_range = `${curR.start}-${nextEnd}`
          delete errors.remote_range
        }
      }
    }
  }
}

function handleRemoteRangeInput(val: string) {
  form.remote_range = val
  clearConflict()
  const trimmed = val.trim()
  if (!trimmed) {
    remoteRangeTouched.value = false
    clearLease()
    if (!localRangeTouched.value) {
      form.local_range = ''
    }
    return
  }
  const lr = parsedLocalRange.value
  remoteRangeTouched.value = !(lr && !lr.error && trimmed === `${lr.start}-${lr.end}`)
  const parsed = parsePortRangeText(trimmed)
  if (!parsed.error) {
    if (
      leaseID.value &&
      leasedStart.value !== null &&
      leasedEnd.value !== null &&
      (parsed.end < leasedStart.value || parsed.start > leasedEnd.value)
    ) {
      clearLease()
    }
    if (!localRangeTouched.value) {
      form.local_range = `${parsed.start}-${parsed.end}`
      delete errors.local_range
    }
    delete errors.remote_range
  } else {
    clearLease()
  }
}

function resyncRemoteToLocal() {
  remoteRangeTouched.value = false
  const lr = parsedLocalRange.value
  if (lr && !lr.error) {
    form.remote_range = `${lr.start}-${lr.end}`
    delete errors.remote_range
    clearLease()
  }
}

async function handleAllocatePort() {
  allocating.value = true
  clearConflict()
  try {
    const body: Record<string, unknown> = {
      network: form.type === 'udp' ? 'udp' : 'tcp',
    }
    if (mode.value === 'range') {
      const lr = parsedLocalRange.value
      const rr = parsedRemoteRange.value
      const cnt = (lr && !lr.error ? lr.count : 0) || (rr && !rr.error ? rr.count : 10)
      body.count = Math.min(MAX_PORT_RANGE_SPAN, Math.max(2, cnt))
    }
    const res = await apiRequest<AllocateResponse>('/ports/allocate', {
      method: 'POST',
      body,
    })
    leaseID.value = res.lease_id
    leasedStart.value = res.port
    leasedEnd.value = res.port_end && res.port_end > res.port ? res.port_end : res.port

    if (mode.value === 'range') {
      const end = res.port_end && res.port_end > res.port ? res.port_end : res.port
      form.remote_range = `${res.port}-${end}`
      remoteRangeTouched.value = true
      if (!localRangeTouched.value) {
        form.local_range = `${res.port}-${end}`
      }
      delete errors.remote_range
      delete errors.local_range
      message.success(`已分配连续空闲端口段 ${res.port}-${end}（共 ${end - res.port + 1} 个）`)
    } else {
      form.remote_port = res.port
      delete errors.remote_port
      message.success(`已分配空闲端口 ${res.port}`)
    }
  } catch (err) {
    message.error(err instanceof Error ? err.message : '获取空闲端口失败')
  } finally {
    allocating.value = false
  }
}

function applySuggestedRange() {
  const c = conflictState.value
  if (!c || !c.suggestedStart) return
  if (mode.value === 'range' && c.suggestedEnd && c.suggestedEnd > c.suggestedStart) {
    form.remote_range = `${c.suggestedStart}-${c.suggestedEnd}`
    remoteRangeTouched.value = true
    if (!localRangeTouched.value) {
      form.local_range = `${c.suggestedStart}-${c.suggestedEnd}`
    }
    delete errors.remote_range
    delete errors.local_range
    message.success(`已切换为空闲端口段 ${c.suggestedStart}-${c.suggestedEnd}，可重新点击创建`)
  } else {
    form.remote_port = c.suggestedStart
    delete errors.remote_port
    message.success(`已切换为空闲端口 ${c.suggestedStart}，可重新点击创建`)
  }
  clearLease()
  clearConflict()
}

function validate(): boolean {
  for (const k of Object.keys(errors)) delete errors[k]

  if (!form.name.trim()) {
    errors.name = '请填写隧道名称（如 web、ssh、game）'
  }
  if (!form.local_host.trim()) {
    errors.local_host = '请填写本地地址（如 127.0.0.1）'
  }

  if (mode.value === 'single') {
    if (!form.local_port || form.local_port < 1 || form.local_port > 65535) {
      errors.local_port = '请填写 1–65535 之间的本地端口'
    }
    if (form.type !== 'http' && (!form.remote_port || form.remote_port < 1 || form.remote_port > 65535)) {
      errors.remote_port = '请填写远程端口，或点击「获取空闲端口」自动分配'
    }
    if (form.type === 'http' && !httpUsesDomain.value && (!form.remote_port || form.remote_port < 1)) {
      errors.remote_port = '未配置域名时请填写远程端口，或点击「获取空闲端口」'
    }
  } else {
    const lrText = form.local_range.trim()
    const rrText = form.remote_range.trim()
    const lr = parsePortRangeText(lrText)
    const rr = parsePortRangeText(rrText)

    if (!lrText && !rrText) {
      errors.local_range = '请先填写本地端口范围，例如 5244-5255（上限 100 个端口）'
      errors.remote_range = '请填写远程端口范围，或点击「获取空闲端口段」'
    } else if (lrText && lr.error) {
      // Allow single starting port in local_range only when remote_range is valid
      if (!rr.error) {
        const lStart = parseLocalRangeStart(lrText, rr.end - rr.start)
        if (lStart.error) {
          errors.local_range = lStart.error
        }
      } else {
        errors.local_range = lr.error
      }
    } else if (rr.error) {
      errors.remote_range = rr.error
    } else if (!inPortPool(rr.start, rr.end)) {
      errors.remote_range = `远程端口必须在服务端可用端口池 ${portPoolLabel.value} 内，请修改或点击「获取空闲端口段」`
    } else if (!lr.error && rr.count !== lr.count) {
      const suggestEnd = rr.start + lr.count - 1
      errors.remote_range = inPortPool(rr.start, suggestEnd)
        ? `远程端口数量（${rr.count} 个）需与本地端口数量（${lr.count} 个）一致，可点击「获取空闲端口段」分配 ${lr.count} 个端口，或改为 ${rr.start}-${suggestEnd}`
        : `远程端口数量（${rr.count} 个）需与本地端口数量（${lr.count} 个）一致，请点击「获取空闲端口段」在端口池 ${portPoolLabel.value} 内分配 ${lr.count} 个端口`
    } else if (!lrText && !rr.error) {
      // User only filled remote_range -> auto-match local_range
      form.local_range = `${rr.start}-${rr.end}`
    }
  }

  const firstKey = Object.keys(errors)[0]
  if (firstKey) {
    const el = document.querySelector(`[data-field="${firstKey}"]`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    return false
  }
  return true
}

function formatLocalHostPort(hostRaw: string, port: number): string {
  const host = hostRaw.trim().replace(/^\[|\]$/g, '')
  return host.includes(':') ? `[${host}]:${port}` : `${host}:${port}`
}

async function handleSubmit() {
  if (!validate()) return
  submitting.value = true
  clearConflict()
  try {
    const hosts: string[] = []
    if (mode.value === 'single' && form.type === 'http' && form.primary_host.trim()) {
      hosts.push(form.primary_host.trim())
    }

    let remotePort = 0
    let remotePortEnd = 0
    let localAddr = ''
    let useLease: string | undefined

    if (mode.value === 'range') {
      const rr = parsePortRangeText(form.remote_range)
      const span = rr.end - rr.start
      const lr = parseLocalRangeStart(form.local_range || `${rr.start}-${rr.end}`, span)
      remotePort = rr.start
      remotePortEnd = rr.end
      localAddr = formatLocalHostPort(form.local_host, lr.start)
      if (
        leaseID.value &&
        leasedStart.value !== null &&
        leasedEnd.value !== null &&
        !(rr.end < leasedStart.value || rr.start > leasedEnd.value)
      ) {
        useLease = leaseID.value
      }
    } else {
      remotePort = form.remote_port && form.remote_port > 0 ? form.remote_port : 0
      localAddr = formatLocalHostPort(form.local_host, form.local_port as number)
      if (leaseID.value && remotePort === leasedStart.value && leasedEnd.value === leasedStart.value) {
        useLease = leaseID.value
      }
    }

    const res = await apiRequest<{ tunnel: Tunnel }>('/tunnels', {
      method: 'POST',
      body: {
        name: form.name.trim(),
        node_id: '',
        type: form.type,
        transport: form.transport,
        local: localAddr,
        remote_port: remotePort,
        remote_port_end: remotePortEnd > remotePort ? remotePortEnd : 0,
        hosts,
        bandwidth_kb: form.bandwidth_kb || 0,
        quota_mb: form.quota_mb || 0,
        enabled: true,
        lease_id: useLease,
      },
    })

    createdTunnel.value = res.tunnel
    clearLease()
    clearConflict()
    message.success(`隧道「${res.tunnel.name}」创建完成`)
    void dashStore.fetchDashboard(true)
  } catch (err) {
    if (err instanceof APIError && err.conflicts && err.conflicts.length > 0) {
      conflictState.value = {
        message: err.message,
        conflicts: err.conflicts,
        suggestedStart: err.suggestedStart,
        suggestedEnd: err.suggestedEnd,
      }
      message.error(err.message)
    } else {
      message.error(err instanceof Error ? err.message : '创建隧道失败')
    }
  } finally {
    submitting.value = false
  }
}

function resetForAnother() {
  createdTunnel.value = null
  form.name = ''
  form.local_host = ''
  form.local_port = null
  form.local_range = ''
  form.transport = 'tcp'
  form.remote_port = null
  form.remote_range = ''
  form.primary_host = ''
  form.bandwidth_kb = null
  form.quota_mb = null
  localRangeTouched.value = false
  remoteRangeTouched.value = false
  clearLease()
  clearConflict()
}
</script>

<template>
  <div class="create-wrap">
    <Transition name="nfr-page" mode="out-in">
      <!-- Result Card -->
      <section v-if="createdTunnel" key="result" class="nfr-card result-card">
        <NResult
          status="success"
          title="隧道创建完成"
          :description="`将启动配置填入客户端并运行后，外部即可访问「${createdTunnel.name}」`"
        >
          <template #icon>
            <NIcon :size="44" color="var(--nfr-online-text)"><CheckmarkCircleOutline /></NIcon>
          </template>

          <div class="result-addr-box">
            <div class="result-addr nfr-mono nfr-break">{{ tunnelPublicAddress(createdTunnel) }}</div>
            <div class="result-local nfr-mono">
              本地服务：{{ tunnelLocalDisplay(createdTunnel) }}
              <NTag
                v-if="isPortRangeTunnel(createdTunnel)"
                size="tiny"
                :bordered="false"
                type="info"
                class="result-span-tag"
              >
                共 {{ tunnelPortCount(createdTunnel) }} 端口
              </NTag>
            </div>
          </div>

          <template #footer>
            <NSpace justify="center" :wrap="true" :size="10">
              <NButton type="primary" class="nfr-touch-btn" @click="configModalOpen = true">
                <template #icon><NIcon><DocumentTextOutline /></NIcon></template>
                生成启动配置
              </NButton>
              <NButton secondary class="nfr-touch-btn" @click="router.push({ name: 'tunnels' })">
                前往隧道管理
              </NButton>
              <NButton quaternary class="nfr-touch-btn" @click="resetForAnother">
                <template #icon><NIcon><RefreshOutline /></NIcon></template>
                继续创建
              </NButton>
            </NSpace>
          </template>
        </NResult>
      </section>

      <!-- Creation Form -->
      <section v-else key="form" class="nfr-card form-card">
        <div class="form-head">
          <h2 class="nfr-page-title">创建隧道</h2>
          <p class="nfr-page-subtitle">带 * 为必填，创建后在隧道管理中生成启动配置给客户端运行</p>
        </div>

        <!-- Distinct Mode Switcher: Single Port vs Port Range -->
        <div class="mode-switcher" role="tablist" aria-label="穿透模式选择">
          <button
            type="button"
            role="tab"
            :aria-selected="mode === 'single'"
            class="mode-tab"
            :class="{ active: mode === 'single' }"
            @click="mode = 'single'"
          >
            <NIcon :size="18"><LinkOutline /></NIcon>
            <div class="mode-tab-text">
              <span class="mode-tab-title">普通单端口穿透</span>
              <span class="mode-tab-desc">TCP / HTTP / UDP 单端口或域名</span>
            </div>
          </button>

          <button
            type="button"
            role="tab"
            :aria-selected="mode === 'range'"
            class="mode-tab"
            :class="{ active: mode === 'range' }"
            @click="mode = 'range'"
          >
            <NIcon :size="18"><LayersOutline /></NIcon>
            <div class="mode-tab-text">
              <span class="mode-tab-title">端口范围穿透</span>
              <span class="mode-tab-desc">TCP / UDP 连续段 · 上限 {{ MAX_PORT_RANGE_SPAN }} 端口</span>
            </div>
          </button>
        </div>

        <NForm label-placement="top" @submit.prevent="handleSubmit">
          <NFormItem
            label="隧道名称 *"
            :validation-status="errors.name ? 'error' : undefined"
            :feedback="errors.name"
            data-field="name"
          >
            <NInput
              v-model:value="form.name"
              :placeholder="mode === 'range' ? '便于区分用途（如 game-tcp、webrtc-udp）' : '便于区分用途（如 web、ssh）'"
              clearable
            />
          </NFormItem>

          <NFormItem label="协议类型 *" data-field="type">
            <div class="proto-wrap">
              <NRadioGroup v-model:value="form.type" size="medium" class="proto-group">
                <NRadioButton value="tcp">TCP</NRadioButton>
                <NRadioButton v-if="mode === 'single'" value="http">HTTP</NRadioButton>
                <NRadioButton value="udp">UDP</NRadioButton>
              </NRadioGroup>
              <span v-if="mode === 'range'" class="field-hint">
                端口范围穿透按协议分开创建；若需同时穿透 TCP 和 UDP，请分别创建一条隧道。
              </span>
            </div>
          </NFormItem>

          <!-- SINGLE PORT MODE FIELDS -->
          <template v-if="mode === 'single'">
            <div class="local-grid">
              <NFormItem
                label="本地地址 *"
                :validation-status="errors.local_host ? 'error' : undefined"
                :feedback="errors.local_host"
                data-field="local_host"
              >
                <NInput v-model:value="form.local_host" placeholder="如 127.0.0.1" clearable />
              </NFormItem>

              <NFormItem
                label="本地端口 *"
                :validation-status="errors.local_port ? 'error' : undefined"
                :feedback="errors.local_port"
                data-field="local_port"
              >
                <NInputNumber
                  v-model:value="form.local_port"
                  :min="1"
                  :max="65535"
                  placeholder="如 8080"
                  class="full-w"
                />
              </NFormItem>
            </div>

            <NFormItem v-if="form.type === 'http'" label="绑定域名（选填）">
              <NInput
                v-model:value="form.primary_host"
                :placeholder="serverDomain ? `留空自动分配 *.${serverDomain}` : '如 app.example.com（也可留空走端口）'"
                clearable
              />
            </NFormItem>

            <NFormItem
              :label="form.type === 'http' && httpUsesDomain ? '远程端口（选填）' : '远程端口 *'"
              :validation-status="errors.remote_port ? 'error' : undefined"
              :feedback="errors.remote_port"
              data-field="remote_port"
            >
              <div class="remote-port-row">
                <NInputNumber
                  v-model:value="form.remote_port"
                  :min="1"
                  :max="65535"
                  placeholder="如 20001"
                  class="port-stepper"
                />
                <NButton
                  secondary
                  class="nfr-touch-btn alloc-btn"
                  :loading="allocating"
                  @click="handleAllocatePort"
                >
                  获取空闲端口
                </NButton>
              </div>
            </NFormItem>
          </template>

          <!-- PORT RANGE MODE FIELDS (Local FIRST, Remote BELOW) -->
          <template v-else>
            <div class="local-grid">
              <NFormItem
                label="本地地址 *"
                :validation-status="errors.local_host ? 'error' : undefined"
                :feedback="errors.local_host"
                data-field="local_host"
              >
                <NInput v-model:value="form.local_host" placeholder="如 127.0.0.1" clearable />
              </NFormItem>

              <NFormItem
                :validation-status="errors.local_range ? 'error' : undefined"
                :feedback="errors.local_range"
                data-field="local_range"
              >
                <template #label>
                  <div class="local-range-label">
                    <span>本地端口范围 *</span>
                    <span v-if="!localRangeTouched && form.local_range" class="sync-pill">已自动匹配</span>
                  </div>
                </template>
                <NInput
                  :value="form.local_range"
                  placeholder="如 2333-2360（上限 100 端口）"
                  clearable
                  class="nfr-mono"
                  @update:value="handleLocalRangeInput"
                />
              </NFormItem>
            </div>

            <NFormItem
              :validation-status="errors.remote_range ? 'error' : undefined"
              :feedback="errors.remote_range"
              data-field="remote_range"
            >
              <template #label>
                <div class="local-range-label">
                  <span>远程端口范围 *</span>
                  <span
                    v-if="!remoteRangeTouched && form.remote_range && parsedLocalRange && !parsedLocalRange.error && inPortPool(parsedLocalRange.start, parsedLocalRange.end)"
                    class="sync-pill"
                  >
                    已自动匹配本地
                  </span>
                  <button
                    v-else-if="remoteRangeTouched && parsedLocalRange && !parsedLocalRange.error && inPortPool(parsedLocalRange.start, parsedLocalRange.end) && form.remote_range.trim() !== `${parsedLocalRange.start}-${parsedLocalRange.end}`"
                    type="button"
                    class="resync-btn"
                    @click="resyncRemoteToLocal"
                  >
                    恢复与本地同端口
                  </button>
                </div>
              </template>
              <div class="range-input-stack">
                <div class="remote-port-row">
                  <NInput
                    :value="form.remote_range"
                    :placeholder="`端口池 ${portPoolLabel}，手填或点右侧获取`"
                    clearable
                    class="port-stepper nfr-mono"
                    @update:value="handleRemoteRangeInput"
                  />
                  <NButton
                    secondary
                    class="nfr-touch-btn alloc-btn"
                    :loading="allocating"
                    @click="handleAllocatePort"
                  >
                    获取空闲端口段
                  </NButton>
                </div>
                <div class="range-meta-row">
                  <NTag
                    v-if="parsedRemoteRange && !parsedRemoteRange.error"
                    size="small"
                    :bordered="false"
                    :type="inPortPool(parsedRemoteRange.start, parsedRemoteRange.end) ? 'info' : 'error'"
                    class="nfr-mono"
                  >
                    共 {{ parsedRemoteRange.count }} / {{ MAX_PORT_RANGE_SPAN }} 个端口
                    {{ inPortPool(parsedRemoteRange.start, parsedRemoteRange.end) ? '' : `（超出端口池 ${portPoolLabel}）` }}
                  </NTag>
                  <span v-else class="field-hint">
                    <template v-if="parsedLocalRange && !parsedLocalRange.error && !inPortPool(parsedLocalRange.start, parsedLocalRange.end)">
                      可用端口池 {{ portPoolLabel }}：点击「获取空闲端口段」将按本地 {{ parsedLocalRange.count }} 个端口自动分配
                    </template>
                    <template v-else>
                      可用端口池 {{ portPoolLabel }}（上限 {{ MAX_PORT_RANGE_SPAN }} 个），可手填或点「获取空闲端口段」按本地端口数分配
                    </template>
                  </span>
                </div>
              </div>
            </NFormItem>

            <div v-if="rangeMappingPreview" class="mapping-preview nfr-mono">
              <NIcon :size="15"><SwapHorizontalOutline /></NIcon>
              <span class="nfr-break">{{ rangeMappingPreview }}</span>
            </div>
          </template>

          <!-- Conflict Alert with 1-Click Clean Range Replacement -->
          <NAlert
            v-if="conflictState"
            type="error"
            :bordered="false"
            class="conflict-alert"
            title="端口冲突，无法创建"
          >
            <div class="conflict-body">
              <div class="conflict-summary">{{ conflictState.message }}</div>
              <ul class="conflict-list">
                <li
                  v-for="item in conflictState.conflicts.slice(0, 6)"
                  :key="item.port"
                  class="conflict-item nfr-mono"
                >
                  <span class="conflict-port">:{{ item.port }}</span>
                  <span class="conflict-reason">{{ item.reason }}</span>
                </li>
                <li v-if="conflictState.conflicts.length > 6" class="conflict-more">
                  … 其余 {{ conflictState.conflicts.length - 6 }} 个冲突端口已省略
                </li>
              </ul>
              <div v-if="conflictState.suggestedStart" class="conflict-actions">
                <NButton size="small" type="primary" @click="applySuggestedRange">
                  一键改用空闲{{ conflictState.suggestedEnd && conflictState.suggestedEnd > conflictState.suggestedStart
                    ? `段 ${conflictState.suggestedStart}-${conflictState.suggestedEnd}`
                    : `端口 ${conflictState.suggestedStart}` }}
                </NButton>
              </div>
            </div>
          </NAlert>

          <NCollapse class="adv-collapse">
            <NCollapseItem title="高级配置（可选）" name="adv">
              <NAlert type="warning" :bordered="false" class="adv-warn">
                <template #icon><NIcon><WarningOutline /></NIcon></template>
                该区域仅推荐技术用户修改，配置错误会导致隧道无法启动。
              </NAlert>

              <NFormItem label="传输协议" data-field="transport">
                <div class="transport-box">
                  <NRadioGroup v-model:value="form.transport" size="small" class="proto-group">
                    <NRadioButton value="tcp">TCP（默认）</NRadioButton>
                    <NRadioButton value="quic">QUIC</NRadioButton>
                  </NRadioGroup>
                  <span class="transport-note">
                    {{ form.transport === 'quic'
                      ? 'QUIC (UDP) 通道，支持原生 RFC 9221 UDP Datagram 低延迟直通（需服务端控制端口放行 UDP）'
                      : 'TLS 1.3 + TCP (yamux) 通道，默认模式，兼容性最佳、可稳定穿透各类运营商与防火墙网络' }}
                  </span>
                </div>
              </NFormItem>

              <div class="local-grid">
                <NFormItem label="带宽限速（KB/s，留空不限）">
                  <NInputNumber v-model:value="form.bandwidth_kb" :min="0" placeholder="留空不限速" class="full-w" />
                </NFormItem>
                <NFormItem label="月流量配额（MB，留空不限）">
                  <NInputNumber v-model:value="form.quota_mb" :min="0" placeholder="留空不限额" class="full-w" />
                </NFormItem>
              </div>
            </NCollapseItem>
          </NCollapse>

          <NButton
            type="primary"
            size="large"
            block
            attr-type="submit"
            class="nfr-touch-btn submit-btn"
            :loading="submitting"
          >
            {{ mode === 'range' ? '创建端口范围隧道' : '创建隧道' }}
          </NButton>
        </NForm>
      </section>
    </Transition>

    <TunnelConfigModal v-model:show="configModalOpen" :tunnel="createdTunnel" />
  </div>
</template>

<style scoped>
.create-wrap {
  max-width: 580px;
  margin: 0 auto;
  width: 100%;
}

.form-head {
  margin-bottom: 14px;
}

.mode-switcher {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  padding: 5px;
  margin-bottom: 18px;
  border-radius: 10px;
  border: 1px solid var(--nfr-border);
  background: var(--nfr-subtle);
}

.mode-tab {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: var(--nfr-text-secondary);
  cursor: pointer;
  text-align: left;
  transition: background-color 0.18s ease, border-color 0.18s ease, color 0.18s ease, box-shadow 0.18s ease;
}

.mode-tab:hover {
  color: var(--nfr-text);
  background: color-mix(in srgb, var(--nfr-card) 60%, transparent);
}

.mode-tab.active {
  background: var(--nfr-card);
  color: var(--nfr-primary);
  border-color: color-mix(in srgb, var(--nfr-primary) 34%, var(--nfr-border));
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.06);
}

.mode-tab-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.mode-tab-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.3;
}

.mode-tab.active .mode-tab-title {
  color: var(--nfr-primary);
}

.mode-tab-desc {
  font-size: 11.5px;
  color: var(--nfr-text-secondary);
  line-height: 1.3;
}

.local-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.full-w {
  width: 100%;
}

.proto-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.proto-group {
  display: flex;
  width: 100%;
}

.proto-group :deep(.n-radio-button) {
  flex: 1;
  text-align: center;
}

.field-hint {
  font-size: 12px;
  color: var(--nfr-text-secondary);
  line-height: 1.45;
}

.range-input-stack {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.remote-port-row {
  display: flex;
  gap: 8px;
  width: 100%;
  align-items: center;
}

.range-alloc-group {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.range-count-input {
  width: 78px;
}

.range-meta-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 22px;
}

.port-stepper {
  flex: 1;
  min-width: 0;
}

.alloc-btn {
  flex-shrink: 0;
  white-space: nowrap;
}

.local-range-label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.sync-pill {
  font-size: 11px;
  font-weight: 500;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--nfr-online-bg);
  color: var(--nfr-online-text);
}

.resync-btn {
  border: none;
  background: none;
  padding: 0;
  font-size: 11.5px;
  color: var(--nfr-primary);
  cursor: pointer;
}

.resync-btn:hover {
  text-decoration: underline;
}

.mapping-preview {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: -6px 0 16px;
  padding: 9px 12px;
  border-radius: 8px;
  border: 1px solid color-mix(in srgb, var(--nfr-primary) 24%, var(--nfr-border));
  background: color-mix(in srgb, var(--nfr-primary) 6%, var(--nfr-subtle));
  color: var(--nfr-text);
  font-size: 12.5px;
  line-height: 1.45;
}

.conflict-alert {
  margin-bottom: 14px;
}

.conflict-body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.conflict-summary {
  font-size: 13px;
  line-height: 1.45;
}

.conflict-list {
  margin: 0;
  padding-left: 16px;
  display: flex;
  flex-direction: column;
  gap: 3px;
  font-size: 12px;
}

.conflict-item {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.conflict-port {
  font-weight: 600;
}

.conflict-reason {
  color: var(--nfr-text-secondary);
}

.conflict-more {
  font-size: 12px;
  color: var(--nfr-text-secondary);
}

.conflict-actions {
  padding-top: 2px;
}

.adv-collapse {
  margin: 6px 0 18px;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--nfr-border);
  background: var(--nfr-subtle);
}

.adv-warn {
  margin-bottom: 12px;
}

.transport-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.transport-note {
  font-size: 12px;
  color: var(--nfr-text-secondary);
}

.submit-btn {
  font-weight: 600;
}

.result-card {
  padding: 28px 20px;
}

.result-addr-box {
  padding: 14px;
  border-radius: 10px;
  border: 1px solid var(--nfr-border);
  background: var(--nfr-subtle);
  text-align: center;
}

.result-addr {
  font-size: 18px;
  font-weight: 600;
  color: var(--nfr-text);
}

.result-local {
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--nfr-text-secondary);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  justify-content: center;
}

.result-span-tag {
  vertical-align: middle;
}

@media (max-width: 520px) {
  .mode-switcher {
    grid-template-columns: 1fr;
  }

  .local-grid {
    grid-template-columns: 1fr;
    gap: 0;
  }

  .remote-port-row {
    flex-direction: column;
    align-items: stretch;
  }

  .range-alloc-group {
    width: 100%;
  }

  .range-alloc-group .alloc-btn {
    flex: 1;
  }

  .alloc-btn {
    width: 100%;
  }
}
</style>
