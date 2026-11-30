<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CloudDownloadOutline, LogOutOutline, PersonOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'
import {
  clamp,
  createSpring,
  lerp,
  rectCenter,
  rectFromCenter,
  riseAndFall,
  type BoxRect,
} from '@/utils/liquidSpring'

export interface OrbAnchor {
  top: number
  left: number
  right: number
  bottom: number
  width: number
  height: number
}

interface MorphSnapshot {
  platter: BoxRect
  radius: number
  droplet: BoxRect
  heroAvatar: BoxRect
  progress: number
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

// Exact prism_ui dual-spring & droplet parameters (zero abrupt stop or tail jump!)
const OPEN_MIN_DURATION = 0.48
const OPEN_MAX_DURATION = 0.82
const DISMISS_DURATION = 0.56
const CARD_WIDTH = 152
const CARD_RADIUS = 18
const ANCHOR_GAP = 8
const DROPLET_SHARE = 0.25
const PLATTER_IN_CONTROL = 0.41
const CORNERS_DELAY = 0.07
const CORNERS_REACH_PER_WIDTH = 0.46
const DROPLET_CONTENT_OUT = 0.14

// Exact avatar target slot inside .morph-menu-card:
// 1px border + 6px card padding + 6px row padding-left = 13px
// 1px border + 6px card padding + 5px row padding-top = 12px
// slot size = 32x32
const HERO_SLOT_OFFSET_X = 13
const HERO_SLOT_OFFSET_Y = 12
const HERO_SLOT_SIZE = 32

const openSpring = createSpring({ mass: 1, stiffness: 360, dampingRatio: 0.78 }, 0, 1)
const cornersSpring = createSpring({ mass: 1, stiffness: 300, dampingRatio: 0.78 }, 1, 0)
const dropletSpring = createSpring({ mass: 1, stiffness: 165, dampingRatio: 0.82 }, 0, 1)

function easeOutQuad(t: number): number {
  const c = clamp(t, 0, 1)
  return 1 - (1 - c) * (1 - c)
}

function easeInQuad(t: number): number {
  const c = clamp(t, 0, 1)
  return c * c
}

// Minimal reactive state — ZERO Vue reactive mutations inside rAF for locked 60/120fps!
const mounted = ref(false)
const interactive = ref(false)
const expanded = ref(false)

const platterRef = ref<HTMLElement | null>(null)
const dropletRef = ref<HTMLElement | null>(null)
const clipRef = ref<HTMLElement | null>(null)
const menuCardRef = ref<HTMLElement | null>(null)
const heroRef = ref<HTMLElement | null>(null)

let rafId: number | null = null
let phase: 'idle' | 'opening' | 'open' | 'closing' = 'idle'
let animStartMs = 0
let prevOpenProgress = 0
let lastOpenSnap: MorphSnapshot | null = null
let closingStart: MorphSnapshot | null = null

// Plain viewport geometry (recomputed only on open / resize — never per frame)
let anchorBox: BoxRect = { left: 0, top: 0, width: 36, height: 36 }
let cardBox: BoxRect = { left: 0, top: 44, width: CARD_WIDTH, height: 152 }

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

function getHeroTarget(): BoxRect {
  return {
    left: cardBox.left + HERO_SLOT_OFFSET_X,
    top: cardBox.top + HERO_SLOT_OFFSET_Y,
    width: HERO_SLOT_SIZE,
    height: HERO_SLOT_SIZE,
  }
}

function measureAndLayout() {
  const card = menuCardRef.value
  const hero = heroRef.value
  const droplet = dropletRef.value
  if (!card || !hero || !droplet) return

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

  // Account for 2px top+bottom border of the frosted glass shell
  const ch = Math.max(134, Math.ceil(card.offsetHeight) + 2)
  const cLeft = clamp(a.right - CARD_WIDTH, 12, Math.max(12, vw - CARD_WIDTH - 12))
  const cTop = Math.min(a.bottom + ANCHOR_GAP, Math.max(12, vh - ch - 16))

  anchorBox = { left: a.left, top: a.top, width: a.width, height: a.height }
  cardBox = { left: cLeft, top: cTop, width: CARD_WIDTH, height: ch }

  // Fix Hero Avatar & Droplet base sizes once — every frame only mutates GPU transform!
  hero.style.width = `${a.width}px`
  hero.style.height = `${a.height}px`
  droplet.style.width = `${a.width}px`
  droplet.style.height = `${a.height}px`
}

/**
 * Writes one animation frame directly to DOM styles (zero Vue reactivity,
 * zero Marching Squares, zero SVG filters, zero clip-path: path(), zero text blur).
 */
function paintMorph(
  platter: BoxRect,
  radius: number,
  droplet: BoxRect,
  dropletOpacity: number,
  heroAvatar: BoxRect,
  platterOpacity: number,
  contentOpacity: number
) {
  const platterEl = platterRef.value
  const dropletEl = dropletRef.value
  const clipEl = clipRef.value
  const cardEl = menuCardRef.value
  const heroEl = heroRef.value
  if (!platterEl || !dropletEl || !clipEl || !cardEl || !heroEl) return

  const px = platter.left.toFixed(2)
  const py = platter.top.toFixed(2)
  const pw = platter.width.toFixed(2)
  const ph = platter.height.toFixed(2)
  const pr = radius.toFixed(2)

  // 1. Frosted Glass Platter (pixel-identical glass/border/shadow during motion & settled!)
  platterEl.style.transform = `translate3d(${px}px, ${py}px, 0)`
  platterEl.style.width = `${pw}px`
  platterEl.style.height = `${ph}px`
  platterEl.style.borderRadius = `${pr}px`
  platterEl.style.opacity = platterOpacity.toFixed(3)

  // 2. Liquid Companion Droplet (100% GPU translate3d + scale)
  const dCenter = rectCenter(droplet)
  const dScaleX = droplet.width / Math.max(1, anchorBox.width)
  const dScaleY = droplet.height / Math.max(1, anchorBox.height)
  const dx = dCenter.x - anchorBox.width * 0.5
  const dy = dCenter.y - anchorBox.height * 0.5
  dropletEl.style.transform = `translate3d(${dx.toFixed(2)}px, ${dy.toFixed(2)}px, 0) scale(${dScaleX.toFixed(4)}, ${dScaleY.toFixed(4)})`
  dropletEl.style.opacity = dropletOpacity.toFixed(3)

  // 3. Menu Content clipped cleanly to exact platter rounded rect (zero text blur!)
  clipEl.style.transform = `translate3d(${px}px, ${py}px, 0)`
  clipEl.style.width = `${pw}px`
  clipEl.style.height = `${ph}px`
  clipEl.style.borderRadius = `${pr}px`

  const contentScale = platter.width / cardBox.width
  const innerOffsetX = (platter.width - 2 - (cardBox.width - 2) * contentScale) * 0.5
  const innerOffsetY = (platter.height - 2 - (cardBox.height - 2) * contentScale) * 0.5
  cardEl.style.transform = `translate3d(${innerOffsetX.toFixed(2)}px, ${innerOffsetY.toFixed(2)}px, 0) scale(${contentScale.toFixed(4)})`
  cardEl.style.opacity = contentOpacity.toFixed(3)

  // 4. Single Continuous Shared-Element Hero Avatar (100% GPU translate3d + scale!)
  const hCenter = rectCenter(heroAvatar)
  const hScale = heroAvatar.width / Math.max(1, anchorBox.width)
  const hx = hCenter.x - anchorBox.width * 0.5
  const hy = hCenter.y - anchorBox.height * 0.5
  heroEl.style.transform = `translate3d(${hx.toFixed(2)}px, ${hy.toFixed(2)}px, 0) scale(${hScale.toFixed(4)})`
}

function evalOpenFrame(timeSec: number): MorphSnapshot {
  const anchor = anchorBox
  const card = cardBox
  const aCenter = rectCenter(anchor)
  const cCenter = rectCenter(card)
  const heroTarget = getHeroTarget()
  const hCenter = rectCenter(heroTarget)

  const progress = openSpring.x(timeSec)
  const orbShortest = Math.min(anchor.width, anchor.height)
  const scale = lerp((PLATTER_IN_CONTROL * orbShortest) / card.width, 1, progress)
  const height = lerp(card.width, card.height, progress)

  const toCardY = cCenter.y - aCenter.y
  const dist = Math.abs(toCardY)
  const dip =
    Math.sign(toCardY || 1) *
    (Math.min(1, dist / 30) * 20 + 0.11 * dist) *
    riseAndFall(timeSec, 0.105, 3.1)

  const platter = rectFromCenter(
    lerp(aCenter.x, cCenter.x, progress),
    lerp(aCenter.y, cCenter.y, progress) + dip,
    Math.max(1, card.width * scale),
    Math.max(1, height * scale)
  )

  const cornerSpringVal = cornersSpring.x(Math.max(0, timeSec - CORNERS_DELAY))
  const corners = CARD_RADIUS + card.width * CORNERS_REACH_PER_WIDTH * cornerSpringVal
  const radius = Math.max(0, Math.min(platter.height * 0.5, corners * scale))

  const extentW = anchor.width * lerp(1, DROPLET_SHARE, progress)
  const extentH = anchor.height * lerp(1, DROPLET_SHARE, progress)
  const sunkX = lerp(aCenter.x, cCenter.x, DROPLET_SHARE)
  const sunkY = lerp(aCenter.y, cCenter.y, DROPLET_SHARE)
  const inset = Math.max(anchor.width, anchor.height) * DROPLET_SHARE * 0.5 + 10
  const targetX = clamp(sunkX, card.left + inset, card.left + card.width - inset)
  const targetY = clamp(sunkY, card.top + inset, card.top + card.height - inset)

  const droplet = rectFromCenter(
    lerp(aCenter.x, targetX, progress),
    lerp(aCenter.y, targetY, progress),
    Math.max(1, extentW),
    Math.max(1, extentH)
  )

  // Shared-Element Hero Avatar glides smoothly from top-right orb straight into the menu header slot!
  const heroAvatar = rectFromCenter(
    lerp(aCenter.x, hCenter.x, progress),
    lerp(aCenter.y, hCenter.y, progress) + dip * 0.42,
    lerp(anchor.width, heroTarget.width, progress),
    lerp(anchor.height, heroTarget.height, progress)
  )

  return { platter, radius, droplet, heroAvatar, progress }
}

function applyOpenFrame(timeSec: number): { progress: number; cornerResidual: number } {
  const snap = evalOpenFrame(timeSec)
  lastOpenSnap = snap

  const settled = clamp(snap.progress, 0, 1)
  const platterOpacity = clamp(settled * 2.2, 0, 1)
  const dropletOpacity = clamp(1 - settled * 1.45, 0, 1)
  const contentOpacity = clamp((settled - 0.1) / 0.72, 0, 1)

  paintMorph(
    snap.platter,
    snap.radius,
    snap.droplet,
    dropletOpacity,
    snap.heroAvatar,
    platterOpacity,
    contentOpacity
  )

  const cornerResidual = cornersSpring.x(Math.max(0, timeSec - CORNERS_DELAY))
  return { progress: snap.progress, cornerResidual }
}

function applySettledOpen() {
  const aCenter = rectCenter(anchorBox)
  const cCenter = rectCenter(cardBox)
  const droplet = rectFromCenter(
    lerp(aCenter.x, cCenter.x, DROPLET_SHARE),
    lerp(aCenter.y, cCenter.y, DROPLET_SHARE),
    anchorBox.width * DROPLET_SHARE,
    anchorBox.height * DROPLET_SHARE
  )
  paintMorph(cardBox, CARD_RADIUS, droplet, 0, getHeroTarget(), 1, 1)
}

function applyReturnFrame(timeSec: number) {
  const anchor = anchorBox
  const card = cardBox
  const aCenter = rectCenter(anchor)
  const heroTarget = getHeroTarget()
  const start = closingStart ?? {
    platter: card,
    radius: CARD_RADIUS,
    droplet: rectFromCenter(
      lerp(aCenter.x, rectCenter(card).x, DROPLET_SHARE),
      lerp(aCenter.y, rectCenter(card).y, DROPLET_SHARE),
      anchor.width * DROPLET_SHARE,
      anchor.height * DROPLET_SHARE
    ),
    heroAvatar: heroTarget,
    progress: 1,
  }

  const from = start.platter
  const fCenter = rectCenter(from)
  const fromDropletCenter = rectCenter(start.droplet)
  const fromHeroCenter = rectCenter(start.heroAvatar)

  // Smooth tail damping so the returning droplet lands gently with zero abrupt snap
  const ringing = 1 - easeInQuad((timeSec - 0.44) / 0.12)
  const progress = 1 + (dropletSpring.x(timeSec) - 1) * ringing

  const toCardY = fCenter.y - aCenter.y
  const away = Math.sign(toCardY || 1)
  const dip = Math.min(0.2 * Math.abs(toCardY), 20) * riseAndFall(timeSec, 0.075, 2.4)
  const lift = Math.min(0.24 * Math.abs(toCardY), 17) * riseAndFall(timeSec, 0.185, 4.6)

  const orbShortest = Math.min(anchor.width, anchor.height)
  const scale = lerp(
    1,
    (PLATTER_IN_CONTROL * orbShortest) / Math.max(from.width, from.height),
    progress
  )

  const platter = rectFromCenter(
    lerp(fCenter.x, aCenter.x, progress),
    lerp(fCenter.y, aCenter.y, progress) + away * dip * ringing,
    Math.max(1, from.width * scale),
    Math.max(1, lerp(from.height, from.width, progress) * scale)
  )
  const platterRadius = Math.max(
    0,
    Math.min(platter.height * 0.5, lerp(start.radius, from.width * 0.5, progress) * scale)
  )

  const droplet = rectFromCenter(
    lerp(fromDropletCenter.x, aCenter.x, progress),
    lerp(fromDropletCenter.y, aCenter.y, progress) - away * lift * ringing,
    Math.max(1, lerp(start.droplet.width, anchor.width, progress)),
    Math.max(1, lerp(start.droplet.height, anchor.height, progress))
  )

  const remaining = clamp(1 - progress, 0, 1)
  const platterOpacity = clamp(remaining * 1.45, 0, 1)
  const dropletOpacity = clamp((progress - 0.18) * 1.6, 0, 1)
  const contentOpacity =
    clamp(start.progress, 0, 1) * (1 - easeOutQuad(timeSec / DROPLET_CONTENT_OUT))

  // Shared-Element Hero Avatar rides smoothly back along the returning droplet with upward lift!
  const heroAvatar = rectFromCenter(
    lerp(fromHeroCenter.x, aCenter.x, progress),
    lerp(fromHeroCenter.y, aCenter.y, progress) - away * lift * 0.55 * ringing,
    Math.max(1, lerp(start.heroAvatar.width, anchor.width, progress)),
    Math.max(1, lerp(start.heroAvatar.height, anchor.height, progress))
  )

  paintMorph(
    platter,
    platterRadius,
    droplet,
    dropletOpacity,
    heroAvatar,
    platterOpacity,
    contentOpacity
  )
}

async function startOpen() {
  stopLoop()
  mounted.value = true
  interactive.value = true
  expanded.value = false
  await nextTick()
  measureAndLayout()

  if (prefersReducedMotion()) {
    phase = 'open'
    applySettledOpen()
    emit('morph-change', true)
    expanded.value = true
    return
  }

  phase = 'opening'
  animStartMs = performance.now()
  prevOpenProgress = 0
  // Paint frame 0 (hero avatar already sitting over exact orb) BEFORE hiding the header orb -> zero 1-frame blink!
  applyOpenFrame(0.001)
  emit('morph-change', true)

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    const { progress, cornerResidual } = applyOpenFrame(t)
    const vel = Math.abs(progress - prevOpenProgress)
    prevOpenProgress = progress

    // Wait for BOTH springs (position/size + corner radius) to converge naturally (zero abrupt stop!)
    const naturallySettled =
      t >= OPEN_MIN_DURATION &&
      Math.abs(progress - 1) < 0.0008 &&
      vel < 0.0006 &&
      Math.abs(cornerResidual) < 0.0025

    if (naturallySettled || t >= OPEN_MAX_DURATION) {
      applySettledOpen()
      phase = 'open'
      expanded.value = true
      rafId = null
      return
    }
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
    mounted.value = false
    emit('morph-change', false)
    return
  }

  closingStart = phase === 'opening' && lastOpenSnap ? lastOpenSnap : null
  phase = 'closing'
  animStartMs = performance.now()
  applyReturnFrame(0.001)

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    if (t >= DISMISS_DURATION) {
      phase = 'idle'
      mounted.value = false
      closingStart = null
      lastOpenSnap = null
      emit('morph-change', false)
      rafId = null
      return
    }
    applyReturnFrame(t)
    rafId = window.requestAnimationFrame(tick)
  }
  rafId = window.requestAnimationFrame(tick)
}

function onPointerDownOutside(ev: PointerEvent) {
  if (!props.show) return
  const target = ev.target as Node | null
  if (clipRef.value && target && clipRef.value.contains(target)) {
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
      <!-- 1. Liquid Companion Droplet (peels off on open, sucks back with rebound on close) -->
      <div ref="dropletRef" class="morph-droplet" aria-hidden="true" />

      <!-- 2. Frosted Glass Platter (pixel-identical glass/border/shadow across motion & settled!) -->
      <div ref="platterRef" class="morph-glass-platter" aria-hidden="true" />

      <!-- 3. Menu Content clipped seamlessly to exact platter bounds -->
      <div
        ref="clipRef"
        class="avatar-popover morph-content-clip"
        :class="{ interactive, expanded }"
        role="menu"
        aria-label="账号选项"
      >
        <div ref="menuCardRef" class="morph-menu-card">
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

      <!-- 4. Continuous Shared-Element Hero Avatar (flies orb <-> menu header purely via GPU transform!) -->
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

/* Liquid Droplet Companion (pure GPU transform + scale, zero SVG!) */
.morph-droplet {
  position: fixed;
  top: 0;
  left: 0;
  z-index: 1;
  border-radius: 50%;
  background: var(--nfr-liquid-menu-bg);
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 6px 18px -6px rgba(15, 23, 42, 0.22);
  pointer-events: none;
  transform-origin: 50% 50%;
  will-change: transform, opacity;
  opacity: 0;
}

/* Authentic FlClash Low-Blur Translucent Frosted Glass Platter (isolated fixed box, pixel-aligned!) */
.morph-glass-platter {
  position: fixed;
  top: 0;
  left: 0;
  z-index: 1;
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
  pointer-events: none;
  contain: layout style;
  opacity: 0;
}

.morph-glass-platter::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background-image: var(--nfr-frost-grain);
  opacity: var(--nfr-frost-grain-opacity);
  pointer-events: none;
}

/* Content Clip Layer (shares exact platter bounds & radius, zero SVG clip-path!) */
.morph-content-clip {
  position: fixed;
  top: 0;
  left: 0;
  z-index: 2;
  padding: 1px;
  overflow: hidden;
  pointer-events: none;
  contain: layout style;
}

.morph-content-clip.interactive {
  pointer-events: auto;
}

.morph-menu-card {
  width: 150px;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  transform-origin: top left;
  will-change: transform, opacity;
  opacity: 0;
}

/* Continuous Shared-Element Hero Avatar (100% GPU transform, zero layout thrash!) */
.morph-hero-avatar {
  position: fixed;
  top: 0;
  left: 0;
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
