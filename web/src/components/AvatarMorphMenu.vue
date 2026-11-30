<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CloudDownloadOutline, LogOutOutline, PersonOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'
import { clamp, createSpring, lerp, riseAndFall } from '@/utils/liquidSpring'

export interface OrbAnchor {
  top: number
  left: number
  right: number
  bottom: number
  width: number
  height: number
}

const props = defineProps<{
  show: boolean
  anchor: OrbAnchor | null
  userInitial: string
}>()

const emit = defineEmits<{
  close: []
  'go-profile': []
  'open-update': []
  logout: []
  'morph-change': [active: boolean]
}>()

const authStore = useAuthStore()
const updateStore = useUpdateStore()

const CARD_WIDTH = 152
const ANCHOR_GAP = 8
// border (1px) + shell padding (6px) + user-row padding (6px left, 5px top)
const HERO_SLOT_OFFSET_X = 13
const HERO_SLOT_OFFSET_Y = 12
const HERO_SLOT_SIZE = 32

const OPEN_MIN_DURATION = 0.36
const OPEN_MAX_DURATION = 0.64
const CLOSE_MIN_DURATION = 0.22
const CLOSE_MAX_DURATION = 0.38

const openSpring = createSpring({ mass: 1, stiffness: 360, dampingRatio: 0.78 }, 0, 1)

// Minimal reactive state — ZERO Vue reactivity inside rAF for locked 60/120fps!
const mounted = ref(false)
const interactive = ref(false)
const expanded = ref(false)

const shellRef = ref<HTMLElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
const heroRef = ref<HTMLElement | null>(null)

let rafId: number | null = null
let phase: 'idle' | 'opening' | 'open' | 'closing' = 'idle'
let curProgress = 0

// Plain geometry state (updated only on open / resize — never per frame)
let geom = {
  cardLeft: 0,
  cardTop: 0,
  cardHeight: 152,
  orbLeft: 0,
  orbTop: 0,
  orbW: 36,
  orbH: 36,
  shellStartDx: 0,
  shellStartDy: 0,
  shellStartSx: 0.24,
  shellStartSy: 0.24,
  heroEndDx: 0,
  heroEndDy: 0,
  heroEndScale: 32 / 36,
}

const hasAdminUpdate = computed(
  () => authStore.isAdmin && (updateStore.hasUpdate || updateStore.upgrading)
)

const prefersReducedMotion = () =>
  typeof window !== 'undefined' &&
  window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

function stopLoop() {
  if (rafId !== null) {
    window.cancelAnimationFrame(rafId)
    rafId = null
  }
}

function measureAndLayout() {
  const shell = shellRef.value
  const hero = heroRef.value
  if (!shell || !hero) return

  const vw = typeof window !== 'undefined' ? window.innerWidth : 1280
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800
  const a = props.anchor ?? {
    top: 10,
    left: vw - 50,
    right: vw - 14,
    bottom: 46,
    width: 36,
    height: 36,
  }

  const ch = Math.max(132, Math.ceil(shell.offsetHeight))
  const cardLeft = clamp(a.right - CARD_WIDTH, 12, Math.max(12, vw - CARD_WIDTH - 12))
  const cardTop = Math.min(a.bottom + ANCHOR_GAP, Math.max(12, vh - ch - 16))

  const orbCx = a.left + a.width * 0.5
  const orbCy = a.top + a.height * 0.5
  const cardCx = cardLeft + CARD_WIDTH * 0.5
  const cardCy = cardTop + ch * 0.5

  const heroTargetCx = cardLeft + HERO_SLOT_OFFSET_X + HERO_SLOT_SIZE * 0.5
  const heroTargetCy = cardTop + HERO_SLOT_OFFSET_Y + HERO_SLOT_SIZE * 0.5

  geom = {
    cardLeft,
    cardTop,
    cardHeight: ch,
    orbLeft: a.left,
    orbTop: a.top,
    orbW: a.width,
    orbH: a.height,
    shellStartDx: orbCx - cardCx,
    shellStartDy: orbCy - cardCy,
    shellStartSx: a.width / CARD_WIDTH,
    shellStartSy: a.height / ch,
    heroEndDx: heroTargetCx - orbCx,
    heroEndDy: heroTargetCy - orbCy,
    heroEndScale: HERO_SLOT_SIZE / Math.max(1, a.width),
  }

  shell.style.left = `${cardLeft}px`
  shell.style.top = `${cardTop}px`
  shell.style.width = `${CARD_WIDTH}px`

  hero.style.left = `${a.left}px`
  hero.style.top = `${a.top}px`
  hero.style.width = `${a.width}px`
  hero.style.height = `${a.height}px`
}

function applyFrame(p: number, dipPx: number, isClosing: boolean) {
  const shell = shellRef.value
  const body = bodyRef.value
  const hero = heroRef.value
  if (!shell || !body || !hero) return

  curProgress = p

  const dx = lerp(geom.shellStartDx, 0, p)
  const dy = lerp(geom.shellStartDy, 0, p) + dipPx
  const sx = Math.max(0.06, lerp(geom.shellStartSx, 1, p))
  const sy = Math.max(0.06, lerp(geom.shellStartSy, 1, p))

  const shellOpacity = isClosing ? clamp(p * 1.4, 0, 1) : clamp(p * 1.55, 0, 1)
  const bodyOpacity = isClosing
    ? clamp((p - 0.24) / 0.52, 0, 1)
    : clamp((p - 0.14) / 0.66, 0, 1)

  shell.style.transform = `translate3d(${dx.toFixed(2)}px, ${dy.toFixed(2)}px, 0) scale(${sx.toFixed(4)}, ${sy.toFixed(4)})`
  shell.style.opacity = shellOpacity.toFixed(3)
  body.style.opacity = bodyOpacity.toFixed(3)

  const hx = geom.heroEndDx * p
  const hy = geom.heroEndDy * p + dipPx * 0.42
  const hs = Math.max(0.1, lerp(1, geom.heroEndScale, p))
  hero.style.transform = `translate3d(${hx.toFixed(2)}px, ${hy.toFixed(2)}px, 0) scale(${hs.toFixed(4)})`
}

function applySettledOpen() {
  const shell = shellRef.value
  const body = bodyRef.value
  const hero = heroRef.value
  if (!shell || !body || !hero) return

  curProgress = 1
  shell.style.transform = ''
  shell.style.opacity = '1'
  body.style.opacity = '1'
  hero.style.transform = `translate3d(${geom.heroEndDx.toFixed(2)}px, ${geom.heroEndDy.toFixed(2)}px, 0) scale(${geom.heroEndScale.toFixed(4)})`
}

async function startOpen() {
  stopLoop()
  const wasClosing = phase === 'closing'
  const startP = wasClosing ? clamp(curProgress, 0, 1) : 0

  mounted.value = true
  interactive.value = true
  expanded.value = false
  emit('morph-change', true)
  await nextTick()
  measureAndLayout()

  if (prefersReducedMotion()) {
    phase = 'open'
    applySettledOpen()
    expanded.value = true
    return
  }

  phase = 'opening'
  const spring =
    startP > 0.01
      ? createSpring({ mass: 1, stiffness: 360, dampingRatio: 0.78 }, startP, 1)
      : openSpring
  const animStartMs = performance.now()
  let prevP = startP
  applyFrame(startP, 0, false)

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    const p = spring.x(t)
    const dip = 7.5 * riseAndFall(t, 0.095, 2.8) * (1 - startP)
    const vel = Math.abs(p - prevP)
    prevP = p

    const naturallySettled =
      t >= OPEN_MIN_DURATION && Math.abs(p - 1) < 0.001 && vel < 0.0008

    if (naturallySettled || t >= OPEN_MAX_DURATION) {
      applySettledOpen()
      phase = 'open'
      expanded.value = true
      rafId = null
      return
    }
    applyFrame(p, dip, false)
    rafId = window.requestAnimationFrame(tick)
  }
  rafId = window.requestAnimationFrame(tick)
}

function startClose() {
  stopLoop()
  if (!mounted.value) return
  interactive.value = false
  expanded.value = false

  if (prefersReducedMotion()) {
    phase = 'idle'
    curProgress = 0
    mounted.value = false
    emit('morph-change', false)
    return
  }

  const startP = clamp(curProgress > 0 ? curProgress : 1, 0.05, 1)
  const closeSpring = createSpring({ mass: 1, stiffness: 340, dampingRatio: 0.9 }, startP, 0)

  phase = 'closing'
  const animStartMs = performance.now()
  let prevP = startP

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    const p = closeSpring.x(t)
    const lift = -4.5 * riseAndFall(t, 0.085, 3.0) * startP
    const vel = Math.abs(p - prevP)
    prevP = p

    const naturallySettled =
      t >= CLOSE_MIN_DURATION && Math.abs(p) < 0.002 && vel < 0.001

    if (naturallySettled || t >= CLOSE_MAX_DURATION) {
      phase = 'idle'
      curProgress = 0
      mounted.value = false
      emit('morph-change', false)
      rafId = null
      return
    }
    applyFrame(Math.max(0, p), lift, true)
    rafId = window.requestAnimationFrame(tick)
  }
  rafId = window.requestAnimationFrame(tick)
}

function onPointerDownOutside(ev: PointerEvent) {
  if (!props.show) return
  const target = ev.target as Node | null
  if (shellRef.value && target && shellRef.value.contains(target)) {
    return
  }
  if (target instanceof Element && target.closest('button[aria-label="用户菜单"]')) {
    return
  }
  emit('close')
}

function onKeyDown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && props.show) {
    ev.preventDefault()
    emit('close')
  }
}

function onResize() {
  if (!mounted.value) return
  measureAndLayout()
  if (phase === 'open') {
    applySettledOpen()
  }
}

watch(
  () => props.show,
  (val) => {
    if (val) {
      void startOpen()
    } else {
      startClose()
    }
  },
  { immediate: true }
)

watch(hasAdminUpdate, async () => {
  if (!mounted.value) return
  await nextTick()
  measureAndLayout()
  if (phase === 'open') {
    applySettledOpen()
  }
})

onMounted(() => {
  document.addEventListener('pointerdown', onPointerDownOutside, true)
  document.addEventListener('keydown', onKeyDown)
  window.addEventListener('resize', onResize, { passive: true })
})

onBeforeUnmount(() => {
  stopLoop()
  document.removeEventListener('pointerdown', onPointerDownOutside, true)
  document.removeEventListener('keydown', onKeyDown)
  window.removeEventListener('resize', onResize)
})
</script>

<template>
  <Teleport to="body">
    <div v-if="mounted" class="liquid-morph-viewport">
      <!-- Single GPU-composited Frosted Glass Menu Shell (zero SVG/clip-path/filter overhead) -->
      <div
        ref="shellRef"
        class="avatar-popover morph-menu-shell"
        :class="{ interactive, expanded }"
        role="menu"
        aria-label="账号选项"
      >
        <div ref="bodyRef" class="morph-menu-body">
          <!-- Identity Header: left 32x32 slot reserved for the flying Hero Avatar -->
          <div class="morph-user-row">
            <span class="morph-avatar-slot" aria-hidden="true" />
            <div class="morph-user-meta">
              <div class="morph-username">{{ authStore.user?.username || '用户' }}</div>
              <div class="morph-user-role">
                {{ authStore.isAdmin ? '管理员' : '普通用户' }}
              </div>
            </div>
          </div>

          <div class="morph-sep" />

          <button
            type="button"
            class="morph-item"
            role="menuitem"
            @click="emit('go-profile')"
          >
            <span class="morph-item-icon">
              <NIcon :size="17"><PersonOutline /></NIcon>
            </span>
            <span class="morph-item-label">用户资料</span>
          </button>

          <button
            v-if="hasAdminUpdate"
            type="button"
            class="morph-item accent"
            role="menuitem"
            @click="emit('open-update')"
          >
            <span class="morph-item-icon">
              <NIcon :size="17"><CloudDownloadOutline /></NIcon>
            </span>
            <span class="morph-item-label">
              {{ updateStore.upgrading ? `正在升级 ${updateStore.upgradeProgress.percent}%` : '发现新版本' }}
            </span>
            <span class="morph-item-dot" aria-hidden="true" />
          </button>

          <button
            type="button"
            class="morph-item danger"
            role="menuitem"
            @click="emit('logout')"
          >
            <span class="morph-item-icon">
              <NIcon :size="17"><LogOutOutline /></NIcon>
            </span>
            <span class="morph-item-label">退出登录</span>
          </button>
        </div>
      </div>

      <!-- Continuous Shared-Element Hero Avatar (flies top-right orb <-> menu header purely via GPU transform) -->
      <div ref="heroRef" class="morph-hero-avatar" aria-hidden="true">
        <span class="morph-orb-inner">
          <img
            v-if="authStore.user?.has_avatar && authStore.user?.avatar_url"
            :src="authStore.user.avatar_url"
            :alt="authStore.user.username"
            class="morph-orb-img"
          />
          <span v-else class="morph-orb-fallback">{{ userInitial }}</span>
        </span>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.liquid-morph-viewport {
  position: fixed;
  inset: 0;
  z-index: 1600;
  overflow: hidden;
  pointer-events: none;
}

/* Single Frosted Glass Shell — authentic FlClash translucency + pure GPU transform animation */
.morph-menu-shell {
  position: fixed;
  width: 152px;
  padding: 6px;
  border-radius: 18px;
  background: var(--nfr-liquid-menu-bg);
  backdrop-filter: blur(var(--nfr-glass-menu-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  -webkit-backdrop-filter: blur(var(--nfr-glass-menu-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 0 0 0.5px var(--nfr-glass-outer-stroke),
    var(--nfr-glass-shadow);
  transform-origin: 50% 50%;
  opacity: 0;
  pointer-events: none;
  contain: layout style;
}

.morph-menu-shell.interactive {
  pointer-events: auto;
}

.morph-menu-shell::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background-image: var(--nfr-frost-grain);
  opacity: var(--nfr-frost-grain-opacity);
  pointer-events: none;
}

.morph-menu-body {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
  opacity: 0;
}

/* Continuous Shared-Element Hero Avatar */
.morph-hero-avatar {
  position: fixed;
  z-index: 4;
  padding: 2px;
  border-radius: 50%;
  border: 1.5px solid var(--nfr-glass-border);
  background: var(--nfr-glass-bg-pill);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 3px 10px -4px rgba(15, 23, 42, 0.22);
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  transform-origin: 50% 50%;
  will-change: transform;
}

.morph-orb-inner {
  width: 100%;
  height: 100%;
  border-radius: 50%;
  overflow: hidden;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--nfr-primary-soft);
  color: var(--nfr-primary);
}

.morph-orb-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.morph-orb-fallback {
  font-size: 13.5px;
  font-weight: 700;
  line-height: 1;
  user-select: none;
}

.morph-user-row {
  height: 42px;
  padding: 5px 6px;
  display: flex;
  align-items: center;
  gap: 9px;
}

.morph-avatar-slot {
  width: 32px;
  height: 32px;
  flex-shrink: 0;
}

.morph-user-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.morph-username {
  font-size: 13px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.25;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.morph-user-role {
  font-size: 10.5px;
  color: var(--nfr-text-secondary);
  line-height: 1.2;
}

.morph-item {
  width: 100%;
  height: 36px;
  padding: 0 9px;
  border: none;
  border-radius: 11px;
  background: transparent;
  color: var(--nfr-text);
  font-size: 13px;
  font-weight: 500;
  font-family: inherit;
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  text-align: left;
  -webkit-tap-highlight-color: transparent;
  transition:
    background-color 140ms var(--nfr-ease-out),
    color 140ms var(--nfr-ease-out),
    transform 220ms var(--nfr-ease-spring);
}

.morph-item:hover {
  background: var(--nfr-glass-pill-active);
}

.morph-item:active {
  transform: scale(0.96);
  transition-duration: 85ms;
}

.morph-item-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  opacity: 0.88;
}

.morph-item-label {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.morph-item.accent {
  color: var(--nfr-id-text);
}

.morph-item.accent:hover {
  background: var(--nfr-id-bg);
}

.morph-item-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--nfr-id-text);
  flex-shrink: 0;
}

.morph-item.danger {
  color: var(--nfr-offline-text);
}

.morph-item.danger:hover {
  background: var(--nfr-offline-bg);
}

.morph-sep {
  height: 1px;
  margin: 4px 8px;
  background: var(--nfr-border);
}
</style>
