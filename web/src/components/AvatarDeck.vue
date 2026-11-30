<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NButton, NIcon, useMessage } from 'naive-ui'
import {
  CheckmarkCircle,
  ChevronDownOutline,
  ChevronUpOutline,
  CloseOutline,
  CloudDownload,
  LogOutOutline,
  Moon,
  PersonOutline,
  PulseOutline,
  Server,
  SettingsOutline,
  Sunny,
  SwapHorizontalOutline,
  Warning,
} from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useDashboardStore } from '@/stores/dashboard'
import { useThemeStore } from '@/stores/theme'
import { useUpdateStore } from '@/stores/update'
import { formatBytes } from '@/utils/format'

export interface AnchorBox {
  top: number
  left: number
  right: number
  bottom: number
  width: number
  height: number
}

interface DeckPose {
  x: number
  y: number
  z: number
  tilt: number
  turn: number
  opacity: number
}

type CardKind = 'account' | 'runtime' | 'system'

const props = defineProps<{
  show: boolean
  anchor: AnchorBox | null
}>()

const emit = defineEmits<{
  close: []
  'go-profile': []
  'go-tunnels': []
  'go-settings': []
  'open-update': []
  logout: []
}>()

const message = useMessage()
const authStore = useAuthStore()
const dashStore = useDashboardStore()
const themeStore = useThemeStore()
const updateStore = useUpdateStore()

// Exact FlClash LiveStatusDeck CSS 3D card stack poses (-1 swiped away -> 3 deep in queue).
const POSES: DeckPose[] = [
  { x: 0, y: 110, z: 80, tilt: -14, turn: 0, opacity: 0 },
  { x: 0, y: 0, z: 0, tilt: 0, turn: 0, opacity: 1 },
  { x: -10, y: -44, z: -70, tilt: 14, turn: 8, opacity: 1 },
  { x: 10, y: -92, z: -140, tilt: 24, turn: -8, opacity: 0.85 },
  { x: 0, y: -120, z: -220, tilt: 32, turn: 0, opacity: 0 },
]

const DRAG_EXTENT = 220
const FLIP_DISTANCE = 60
const FLIP_VELOCITY = 700
const OVERSCROLL = 0.3
const WHEEL_INTERVAL = 350
const CARD_HEIGHT = 312
const STACK_RISE = 54
const ANCHOR_GAP = 10
const WINDOW_EDGE = 16

const winW = ref(typeof window !== 'undefined' ? window.innerWidth : 1280)
const winH = ref(typeof window !== 'undefined' ? window.innerHeight : 800)
const activeIdx = ref(0)
const dragging = ref(false)
const dragOffset = ref(0) // continuous card-position delta during pointer drag

let pointerId: number | null = null
let startY = 0
let startTime = 0
let lastY = 0
let lastTime = 0
let velocityY = 0
let lastWheelAt = 0

const cards = computed<CardKind[]>(() => {
  const list: CardKind[] = ['account', 'runtime']
  if (authStore.isAdmin) {
    list.push('system')
  }
  return list
})

const userInitial = computed(() => {
  const name = authStore.user?.username?.trim() || 'U'
  return name.slice(0, 1).toUpperCase()
})

const abnormalCount = computed(() =>
  dashStore.tunnels.filter((t) => t.enabled && (!t.online || t.target_down || t.quota_paused)).length
)

const runtimeTone = computed<'ok' | 'warn'>(() => {
  if (dashStore.connectionState === 'disconnected') return 'warn'
  if (abnormalCount.value > 0) return 'warn'
  return 'ok'
})

const storageLabel = computed(() =>
  authStore.dbStatus?.mode === 'mysql' ? 'MySQL 引擎' : '加密文件模式'
)

const isMobile = computed(() => winW.value < 768)

const cardWidth = computed(() =>
  isMobile.value ? Math.min(316, Math.max(272, winW.value - 36)) : 320
)

// Compute front card rectangle matching FlClash _frontOf logic.
const frontRect = computed(() => {
  const w = cardWidth.value
  const h = CARD_HEIGHT
  if (isMobile.value) {
    const left = Math.max(12, Math.round((winW.value - w) / 2))
    const top = Math.max(
      STACK_RISE + 24,
      Math.round((winH.value - h) / 2 + 12)
    )
    return { left, top, width: w, height: h }
  }
  const anchorBottom = props.anchor ? props.anchor.bottom : 56
  const maxTop = Math.max(STACK_RISE + 16, winH.value - WINDOW_EDGE - h - 52)
  const top = Math.min(anchorBottom + ANCHOR_GAP + STACK_RISE, maxTop)
  const left = Math.max(16, winW.value - WINDOW_EDGE - 12 - w)
  return { left, top, width: w, height: h }
})

// Origin in stage coordinates pointing directly to the avatar orb for spring bloom/retract.
const bloomOrigin = computed(() => {
  const rect = frontRect.value
  if (!props.anchor) {
    return `${rect.width - 18}px -30px`
  }
  const cx = props.anchor.left + props.anchor.width / 2 - rect.left
  const cy = props.anchor.top + props.anchor.height / 2 - rect.top
  return `${Math.round(cx)}px ${Math.round(cy)}px`
})

const stageStyle = computed(() => ({
  left: `${frontRect.value.left}px`,
  top: `${frontRect.value.top}px`,
  width: `${frontRect.value.width}px`,
  height: `${frontRect.value.height}px`,
  transformOrigin: bloomOrigin.value,
}))

function poseAt(position: number): DeckPose {
  const clamped = Math.max(-1, Math.min(3, position))
  const t = clamped + 1
  const idx = Math.min(Math.floor(t), POSES.length - 2)
  const frac = t - idx
  const a = POSES[idx]
  const b = POSES[idx + 1]
  return {
    x: a.x + (b.x - a.x) * frac,
    y: a.y + (b.y - a.y) * frac,
    z: a.z + (b.z - a.z) * frac,
    tilt: a.tilt + (b.tilt - a.tilt) * frac,
    turn: a.turn + (b.turn - a.turn) * frac,
    opacity: a.opacity + (b.opacity - a.opacity) * frac,
  }
}

function cardStyle(index: number) {
  const rel = index - activeIdx.value - dragOffset.value
  const p = poseAt(rel)
  const isFlat =
    Math.abs(p.x) < 0.01 &&
    Math.abs(p.y) < 0.01 &&
    Math.abs(p.z) < 0.01 &&
    Math.abs(p.tilt) < 0.01 &&
    Math.abs(p.turn) < 0.01
  const transform = isFlat
    ? 'perspective(1000px) translate3d(0px, 0px, 0px)'
    : `perspective(1000px) translate3d(${p.x.toFixed(2)}px, ${p.y.toFixed(2)}px, ${p.z.toFixed(2)}px) rotateX(${p.tilt.toFixed(2)}deg) rotateY(${p.turn.toFixed(2)}deg)`

  return {
    transform,
    opacity: Number(p.opacity.toFixed(3)),
    zIndex: Math.round(20 - rel * 4),
    pointerEvents: rel < -0.35 || p.opacity < 0.1 ? ('none' as const) : ('auto' as const),
  }
}

function stepCard(delta: number) {
  const max = cards.value.length - 1
  const next = Math.max(0, Math.min(max, activeIdx.value + delta))
  activeIdx.value = next
}

function selectCard(idx: number) {
  if (idx === activeIdx.value) return
  if (idx >= 0 && idx < cards.value.length) {
    activeIdx.value = idx
  }
}

function onPointerDown(ev: PointerEvent) {
  const target = ev.target as HTMLElement | null
  if (target?.closest('button, a, input, [role="button"]')) {
    return
  }
  pointerId = ev.pointerId
  startY = ev.clientY
  lastY = ev.clientY
  startTime = performance.now()
  lastTime = startTime
  velocityY = 0
  dragging.value = true
  ;(ev.currentTarget as HTMLElement | null)?.setPointerCapture?.(ev.pointerId)
}

function onPointerMove(ev: PointerEvent) {
  if (!dragging.value || pointerId !== ev.pointerId) return
  const now = performance.now()
  const dt = Math.max(1, now - lastTime)
  velocityY = ((ev.clientY - lastY) / dt) * 1000
  lastY = ev.clientY
  lastTime = now

  const dy = ev.clientY - startY
  // Positive dy (drag down) advances to next card; negative dy pulls previous card back.
  let progress = dy / DRAG_EXTENT
  const max = cards.value.length - 1
  if (activeIdx.value === 0 && progress < 0) {
    progress *= OVERSCROLL
  } else if (activeIdx.value === max && progress > 0) {
    progress *= OVERSCROLL
  }
  dragOffset.value = Math.max(-1.1, Math.min(1.1, progress))
}

function onPointerUp(ev: PointerEvent) {
  if (!dragging.value || pointerId !== ev.pointerId) return
  const dy = ev.clientY - startY
  const max = cards.value.length - 1
  if ((dy > FLIP_DISTANCE || velocityY > FLIP_VELOCITY) && activeIdx.value < max) {
    activeIdx.value += 1
  } else if ((dy < -FLIP_DISTANCE || velocityY < -FLIP_VELOCITY) && activeIdx.value > 0) {
    activeIdx.value -= 1
  }
  dragging.value = false
  dragOffset.value = 0
  pointerId = null
}

function onWheel(ev: WheelEvent) {
  const now = performance.now()
  if (now - lastWheelAt < WHEEL_INTERVAL) return
  if (Math.abs(ev.deltaY) < 12) return
  lastWheelAt = now
  if (ev.deltaY > 0) {
    stepCard(1)
  } else {
    stepCard(-1)
  }
}

function onResize() {
  winW.value = window.innerWidth
  winH.value = window.innerHeight
}

function onKeyDown(ev: KeyboardEvent) {
  if (!props.show) return
  if (ev.key === 'Escape') {
    ev.preventDefault()
    emit('close')
  } else if (ev.key === 'ArrowDown' || ev.key === 'ArrowRight') {
    ev.preventDefault()
    stepCard(1)
  } else if (ev.key === 'ArrowUp' || ev.key === 'ArrowLeft') {
    ev.preventDefault()
    stepCard(-1)
  }
}

async function handleProbeAll() {
  if (dashStore.probingAll) return
  try {
    const list = await dashStore.probeAllTunnels()
    const ok = list.filter((r) => r.status === 'ok').length
    message.success(`探测完成：${ok}/${list.length} 条隧道本地可达`)
  } catch (err) {
    message.error(err instanceof Error ? err.message : '探测失败')
  }
}

async function handleCheckUpdate() {
  try {
    const res = await updateStore.checkNow(true)
    if (res.has_update) {
      emit('close')
    } else {
      message.success(`当前已是最新版本 ${res.current_version}`)
    }
  } catch (err) {
    message.error(err instanceof Error ? err.message : '检查更新失败')
  }
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      activeIdx.value = 0
      dragOffset.value = 0
      dragging.value = false
      onResize()
    }
  }
)

onMounted(() => {
  window.addEventListener('resize', onResize, { passive: true })
  document.addEventListener('keydown', onKeyDown)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  document.removeEventListener('keydown', onKeyDown)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="nfr-deck-overlay">
      <div
        v-if="show"
        class="avatar-deck-overlay"
        role="dialog"
        aria-modal="true"
        aria-label="账号与实时状态卡组"
        @click.self="emit('close')"
        @wheel.prevent="onWheel"
      >
        <div
          class="avatar-deck-stage"
          :class="{ dragging }"
          :style="stageStyle"
          @pointerdown="onPointerDown"
          @pointermove="onPointerMove"
          @pointerup="onPointerUp"
          @pointercancel="onPointerUp"
        >
          <article
            v-for="(kind, idx) in cards"
            :key="kind"
            class="deck-card"
            :class="{
              front: idx === activeIdx,
              behind: idx > activeIdx,
              'avatar-deck-front': idx === 0,
            }"
            :style="cardStyle(idx)"
            @click="idx !== activeIdx ? selectCard(idx) : undefined"
          >
            <!-- Card 0: Account & Quick Controls -->
            <template v-if="kind === 'account'">
              <div class="deck-hero hero-account">
                <button
                  type="button"
                  class="deck-close-btn"
                  aria-label="关闭菜单"
                  @click.stop="emit('close')"
                >
                  <NIcon :size="16"><CloseOutline /></NIcon>
                </button>
                <div class="hero-avatar-ring">
                  <img
                    v-if="authStore.user?.has_avatar && authStore.user?.avatar_url"
                    :src="authStore.user.avatar_url"
                    :alt="authStore.user.username"
                    class="hero-avatar-img"
                  />
                  <span v-else class="hero-avatar-fallback">{{ userInitial }}</span>
                </div>
                <div class="hero-identity">
                  <div class="hero-username">{{ authStore.user?.username || '用户' }}</div>
                  <div class="hero-badges">
                    <span class="hero-role-pill" :class="{ admin: authStore.isAdmin }">
                      {{ authStore.isAdmin ? '管理员' : '普通用户' }}
                    </span>
                    <span class="hero-node-tag nfr-mono">{{ dashStore.info?.name || '本机节点' }}</span>
                  </div>
                </div>
              </div>

              <div class="deck-body" role="menu" aria-label="账号选项">
                <button
                  type="button"
                  class="deck-theme-row"
                  role="menuitem"
                  @click="themeStore.toggleDark()"
                >
                  <span class="deck-theme-left">
                    <Transition name="nfr-icon-swap" mode="out-in">
                      <NIcon :key="themeStore.isDark ? 'sun' : 'moon'" :size="17">
                        <Sunny v-if="themeStore.isDark" />
                        <Moon v-else />
                      </NIcon>
                    </Transition>
                    <span>外观主题</span>
                  </span>
                  <span class="deck-theme-badge">
                    {{ themeStore.isDark ? '深色模式' : '浅色模式' }}
                  </span>
                </button>

                <div class="deck-action-pair">
                  <button
                    type="button"
                    class="deck-pill-btn primary-soft"
                    role="menuitem"
                    @click="emit('go-profile')"
                  >
                    <NIcon :size="16"><PersonOutline /></NIcon>
                    <span>用户资料</span>
                  </button>
                  <button
                    type="button"
                    class="deck-pill-btn danger-soft"
                    role="menuitem"
                    @click="emit('logout')"
                  >
                    <NIcon :size="16"><LogOutOutline /></NIcon>
                    <span>退出登录</span>
                  </button>
                </div>
              </div>
            </template>

            <!-- Card 1: Live Runtime & Traffic Overview -->
            <template v-else-if="kind === 'runtime'">
              <div class="deck-hero" :class="runtimeTone === 'ok' ? 'hero-ok' : 'hero-warn'">
                <div class="hero-status-orb" :class="runtimeTone">
                  <NIcon :size="28">
                    <CheckmarkCircle v-if="runtimeTone === 'ok'" />
                    <Warning v-else />
                  </NIcon>
                </div>
                <div class="hero-stat-title">
                  {{
                    runtimeTone === 'ok'
                      ? '隧道运行平稳'
                      : abnormalCount > 0
                        ? `${abnormalCount} 条隧道待关注`
                        : '实时连接重连中'
                  }}
                </div>
                <div class="hero-stat-sub nfr-mono">
                  在线 {{ dashStore.runningTunnelCount }} / {{ dashStore.tunnels.length }} · 累计
                  {{ formatBytes(dashStore.totalTrafficBytes) }}
                </div>
              </div>

              <div class="deck-body">
                <div class="deck-metric-strip">
                  <div class="metric-cell">
                    <span class="metric-k">累计入站</span>
                    <span class="metric-v nfr-mono">↓ {{ formatBytes(dashStore.totalInBytes) }}</span>
                  </div>
                  <div class="metric-sep" />
                  <div class="metric-cell">
                    <span class="metric-k">累计出站</span>
                    <span class="metric-v nfr-mono">↑ {{ formatBytes(dashStore.totalOutBytes) }}</span>
                  </div>
                </div>

                <div class="deck-action-pair">
                  <NButton
                    secondary
                    round
                    class="deck-nbtn"
                    :loading="dashStore.probingAll"
                    @click="handleProbeAll"
                  >
                    <template #icon><NIcon><PulseOutline /></NIcon></template>
                    一键探测
                  </NButton>
                  <NButton type="primary" round class="deck-nbtn" @click="emit('go-tunnels')">
                    <template #icon><NIcon><SwapHorizontalOutline /></NIcon></template>
                    管理隧道
                  </NButton>
                </div>
              </div>
            </template>

            <!-- Card 2: Admin System & Self-Update Status -->
            <template v-else-if="kind === 'system'">
              <div
                class="deck-hero"
                :class="updateStore.hasUpdate || updateStore.upgrading ? 'hero-update' : 'hero-system'"
              >
                <div
                  class="hero-status-orb"
                  :class="updateStore.hasUpdate || updateStore.upgrading ? 'update' : 'system'"
                >
                  <NIcon :size="28">
                    <CloudDownload v-if="updateStore.hasUpdate || updateStore.upgrading" />
                    <Server v-else />
                  </NIcon>
                </div>
                <div class="hero-stat-title">
                  <template v-if="updateStore.upgrading">
                    正在升级 {{ updateStore.upgradeProgress.percent }}%
                  </template>
                  <template v-else-if="updateStore.hasUpdate">
                    发现新版本 {{ updateStore.status?.latest_version }}
                  </template>
                  <template v-else>
                    系统运行正常
                  </template>
                </div>
                <div class="hero-stat-sub nfr-mono">
                  {{ authStore.version || dashStore.info?.version || 'dev' }} · {{ storageLabel }}
                </div>
              </div>

              <div class="deck-body">
                <div class="deck-sys-hint">
                  <template v-if="updateStore.hasUpdate">
                    支持面板一键安全校验并原地平滑更新，保留全部配置与隧道。
                  </template>
                  <template v-else>
                    数据引擎与在线更新服务就绪，可随时检测新版本或调整全局参数。
                  </template>
                </div>

                <div class="deck-action-pair">
                  <NButton
                    v-if="updateStore.hasUpdate || updateStore.upgrading"
                    type="primary"
                    round
                    class="deck-nbtn full"
                    @click="emit('open-update')"
                  >
                    <template #icon><NIcon><CloudDownload /></NIcon></template>
                    {{ updateStore.upgrading ? '查看升级进度' : '查看更新详情' }}
                  </NButton>
                  <template v-else>
                    <NButton
                      secondary
                      round
                      class="deck-nbtn"
                      :loading="updateStore.checking"
                      @click="handleCheckUpdate"
                    >
                      检查更新
                    </NButton>
                    <NButton type="primary" round class="deck-nbtn" @click="emit('go-settings')">
                      <template #icon><NIcon><SettingsOutline /></NIcon></template>
                      系统设置
                    </NButton>
                  </template>
                </div>
              </div>
            </template>
          </article>

          <!-- Compact glass deck pager pill below front card -->
          <div v-if="cards.length > 1" class="deck-pager" @click.stop>
            <button
              type="button"
              class="pager-step"
              :disabled="activeIdx === 0"
              aria-label="上一张卡片"
              @click="stepCard(-1)"
            >
              <NIcon :size="14"><ChevronUpOutline /></NIcon>
            </button>
            <div class="pager-dots">
              <button
                v-for="(kind, idx) in cards"
                :key="kind"
                type="button"
                class="pager-dot"
                :class="{ active: idx === activeIdx }"
                :aria-label="`切换到第 ${idx + 1} 张卡片`"
                @click="selectCard(idx)"
              />
            </div>
            <button
              type="button"
              class="pager-step"
              :disabled="activeIdx === cards.length - 1"
              aria-label="下一张卡片"
              @click="stepCard(1)"
            >
              <NIcon :size="14"><ChevronDownOutline /></NIcon>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.avatar-deck-overlay {
  position: fixed;
  inset: 0;
  z-index: 2000;
  overflow: hidden;
  background: var(--nfr-glass-scrim);
  backdrop-filter: blur(8px) saturate(135%);
  -webkit-backdrop-filter: blur(8px) saturate(135%);
  touch-action: none;
}

.avatar-deck-stage {
  position: fixed;
  transform-style: preserve-3d;
  user-select: none;
}

.deck-card {
  position: absolute;
  inset: 0;
  border-radius: 22px;
  padding: 8px;
  display: flex;
  flex-direction: column;
  background: var(--nfr-glass-bg-strong);
  backdrop-filter: blur(22px) saturate(185%);
  -webkit-backdrop-filter: blur(22px) saturate(185%);
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    var(--nfr-glass-shadow);
  transition:
    transform var(--nfr-dur-deck) var(--nfr-ease-deck),
    opacity 320ms var(--nfr-ease-out),
    box-shadow 300ms var(--nfr-ease-out);
  will-change: transform, opacity;
  overflow: hidden;
}

.avatar-deck-stage.dragging .deck-card {
  transition: none !important;
}

.deck-card.behind {
  cursor: pointer;
}

.deck-hero {
  position: relative;
  height: 158px;
  border-radius: 15px;
  padding: 16px 14px 14px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  text-align: center;
  overflow: hidden;
  border: 1px solid var(--nfr-glass-border);
}

.hero-account {
  background:
    radial-gradient(circle at 50% 0%, var(--nfr-primary-soft), transparent 72%),
    var(--nfr-subtle);
}

.hero-ok {
  background:
    radial-gradient(circle at 50% 0%, var(--nfr-online-bg), transparent 76%),
    var(--nfr-subtle);
}

.hero-warn {
  background:
    radial-gradient(circle at 50% 0%, var(--nfr-warn-bg), transparent 76%),
    var(--nfr-subtle);
}

.hero-update {
  background:
    radial-gradient(circle at 50% 0%, var(--nfr-id-bg), transparent 76%),
    var(--nfr-subtle);
}

.hero-system {
  background:
    radial-gradient(circle at 50% 0%, var(--nfr-primary-soft), transparent 72%),
    var(--nfr-subtle);
}

.deck-close-btn {
  position: absolute;
  top: 10px;
  right: 10px;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  border: 1px solid var(--nfr-glass-border);
  background: var(--nfr-glass-bg-pill);
  color: var(--nfr-text-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition:
    transform 200ms var(--nfr-ease-spring),
    background-color 150ms var(--nfr-ease-out),
    color 150ms var(--nfr-ease-out);
}

.deck-close-btn:hover {
  color: var(--nfr-text);
  background: var(--nfr-surface);
}

.deck-close-btn:active {
  transform: scale(0.88);
}

.hero-avatar-ring {
  width: 58px;
  height: 58px;
  border-radius: 50%;
  padding: 2px;
  background: var(--nfr-surface);
  border: 1.5px solid var(--nfr-glass-border);
  box-shadow: 0 6px 18px -6px rgba(15, 23, 42, 0.2);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}

.hero-avatar-img {
  width: 100%;
  height: 100%;
  border-radius: 50%;
  object-fit: cover;
  display: block;
}

.hero-avatar-fallback {
  width: 100%;
  height: 100%;
  border-radius: 50%;
  background: var(--nfr-primary-soft);
  color: var(--nfr-primary);
  font-size: 22px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.hero-identity {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  max-width: 100%;
}

.hero-username {
  font-size: 16px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.25;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hero-badges {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  justify-content: center;
}

.hero-role-pill {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--nfr-primary-soft);
  color: var(--nfr-primary);
}

.hero-role-pill.admin {
  background: var(--nfr-id-bg);
  color: var(--nfr-id-text);
}

.hero-node-tag {
  font-size: 11.5px;
  color: var(--nfr-text-secondary);
}

.hero-status-orb {
  width: 52px;
  height: 52px;
  border-radius: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: inset 0 1px 0 var(--nfr-glass-highlight);
}

.hero-status-orb.ok {
  background: var(--nfr-online-bg);
  color: var(--nfr-online-text);
}

.hero-status-orb.warn {
  background: var(--nfr-warn-bg);
  color: var(--nfr-warn-text);
}

.hero-status-orb.update {
  background: var(--nfr-id-bg);
  color: var(--nfr-id-text);
}

.hero-status-orb.system {
  background: var(--nfr-primary-soft);
  color: var(--nfr-primary);
}

.hero-stat-title {
  font-size: 15.5px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.3;
}

.hero-stat-sub {
  font-size: 12px;
  color: var(--nfr-text-secondary);
}

.deck-body {
  flex: 1;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  padding: 12px 6px 6px;
  gap: 10px;
}

.deck-theme-row {
  width: 100%;
  height: 44px;
  padding: 0 14px;
  border-radius: 13px;
  border: 1px solid var(--nfr-border);
  background: var(--nfr-subtle);
  color: var(--nfr-text);
  font-family: inherit;
  font-size: 13.5px;
  font-weight: 500;
  display: flex;
  align-items: center;
  justify-content: space-between;
  cursor: pointer;
  transition:
    transform 210ms var(--nfr-ease-spring),
    background-color 150ms var(--nfr-ease-out),
    border-color 150ms var(--nfr-ease-out);
}

.deck-theme-row:hover {
  border-color: var(--nfr-primary);
}

.deck-theme-row:active {
  transform: scale(0.97);
}

.deck-theme-left {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.deck-theme-badge {
  font-size: 12px;
  color: var(--nfr-text-secondary);
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--nfr-surface);
  border: 1px solid var(--nfr-border);
}

.deck-action-pair {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.deck-pill-btn {
  height: 44px;
  border-radius: 13px;
  border: 1px solid transparent;
  font-family: inherit;
  font-size: 13.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
  transition:
    transform 220ms var(--nfr-ease-spring),
    background-color 150ms var(--nfr-ease-out),
    border-color 150ms var(--nfr-ease-out);
  -webkit-tap-highlight-color: transparent;
}

.deck-pill-btn:active {
  transform: scale(0.95);
  transition-duration: 90ms;
}

.deck-pill-btn.primary-soft {
  background: var(--nfr-primary);
  color: var(--nfr-on-primary);
}

.deck-pill-btn.danger-soft {
  background: var(--nfr-offline-bg);
  color: var(--nfr-offline-text);
  border-color: rgba(220, 38, 38, 0.14);
}

.deck-pill-btn.danger-soft:hover {
  background: rgba(220, 38, 38, 0.16);
}

.deck-metric-strip {
  display: grid;
  grid-template-columns: 1fr 1px 1fr;
  align-items: center;
  padding: 8px 10px;
  border-radius: 13px;
  background: var(--nfr-subtle);
  border: 1px solid var(--nfr-border);
}

.metric-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
}

.metric-k {
  font-size: 11px;
  color: var(--nfr-text-secondary);
}

.metric-v {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--nfr-text);
}

.metric-sep {
  height: 24px;
  background: var(--nfr-border);
}

.deck-sys-hint {
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--nfr-text-secondary);
  text-align: center;
  padding: 4px 6px;
}

.deck-nbtn {
  height: 44px;
  width: 100%;
}

.deck-nbtn.full {
  grid-column: 1 / -1;
}

.deck-pager {
  position: absolute;
  left: 50%;
  top: calc(100% + 14px);
  transform: translateX(-50%);
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 5px 10px;
  border-radius: 999px;
  background: var(--nfr-glass-bg-pill);
  backdrop-filter: blur(18px) saturate(180%);
  -webkit-backdrop-filter: blur(18px) saturate(180%);
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    var(--nfr-glass-dock-shadow);
}

.pager-step {
  width: 24px;
  height: 24px;
  border-radius: 50%;
  border: none;
  background: transparent;
  color: var(--nfr-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition:
    transform 180ms var(--nfr-ease-spring),
    background-color 140ms var(--nfr-ease-out),
    opacity 140ms var(--nfr-ease-out);
}

.pager-step:hover:not(:disabled) {
  background: var(--nfr-glass-pill-active);
}

.pager-step:active:not(:disabled) {
  transform: scale(0.86);
}

.pager-step:disabled {
  opacity: 0.32;
  cursor: default;
}

.pager-dots {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.pager-dot {
  width: 7px;
  height: 7px;
  padding: 0;
  border: none;
  border-radius: 999px;
  background: var(--nfr-text-secondary);
  opacity: 0.38;
  cursor: pointer;
  transition:
    width 280ms var(--nfr-ease-spring-open),
    opacity 180ms var(--nfr-ease-out),
    background-color 180ms var(--nfr-ease-out);
}

.pager-dot.active {
  width: 20px;
  opacity: 1;
  background: var(--nfr-primary);
}

/* Overlay Scrim + Anchor Spring Bloom Transition */
.nfr-deck-overlay-enter-active {
  transition: opacity 240ms var(--nfr-ease-out);
}

.nfr-deck-overlay-leave-active {
  transition: opacity 175ms var(--nfr-ease-in);
}

.nfr-deck-overlay-enter-from,
.nfr-deck-overlay-leave-to {
  opacity: 0;
}

.nfr-deck-overlay-enter-active .avatar-deck-stage {
  transition:
    transform 420ms var(--nfr-ease-deck),
    opacity 220ms var(--nfr-ease-out),
    filter 240ms var(--nfr-ease-out);
}

.nfr-deck-overlay-leave-active .avatar-deck-stage {
  transition:
    transform 175ms var(--nfr-ease-in),
    opacity 150ms var(--nfr-ease-in),
    filter 150ms var(--nfr-ease-in);
}

.nfr-deck-overlay-enter-from .avatar-deck-stage {
  opacity: 0;
  transform: scale(0.24);
  filter: blur(8px);
}

.nfr-deck-overlay-leave-to .avatar-deck-stage {
  opacity: 0;
  transform: scale(0.32);
  filter: blur(6px);
}
</style>
