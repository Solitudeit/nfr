<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CloudDownloadOutline, LogOutOutline, PersonOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'
import {
  buildLiquidGooPath,
  clamp,
  createSpring,
  lerp,
  rectCenter,
  rectFromCenter,
  riseAndFall,
  roundedRectPath,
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

// Natural spring convergence parameters (eliminates abrupt tail cutoff!)
const OPEN_MIN_DURATION = 0.48
const OPEN_MAX_DURATION = 0.82
const DISMISS_DURATION = 0.56
const CARD_WIDTH = 152
const CARD_RADIUS = 18
const ANCHOR_GAP = 8
const STAGE_PAD = 64
const DROPLET_BLEND = 26
const DROPLET_SHARE = 0.25
const PLATTER_IN_CONTROL = 0.41
const CORNERS_DELAY = 0.07
const CORNERS_REACH_PER_WIDTH = 0.46
const OPEN_CONTENT_BLUR = 3.6
const OPEN_BLUR_BUMP = 1.6
const DROPLET_CONTENT_OUT = 0.11

// Exact avatar target slot inside .morph-menu-card:
// card padding (6px) + user-row padding-left (6px) = 12px from card left
// card padding (6px) + user-row padding-top (5px) = 11px from card top
// slot size = 32x32
const HERO_SLOT_OFFSET_X = 12
const HERO_SLOT_OFFSET_Y = 11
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

function easeInOutSine(t: number): number {
  const c = clamp(t, 0, 1)
  return -(Math.cos(Math.PI * c) - 1) / 2
}

const mounted = ref(false)
const settledOpen = ref(false)
const phase = ref<'idle' | 'opening' | 'open' | 'closing'>('idle')

const menuCardRef = ref<HTMLElement | null>(null)
const measureRef = ref<HTMLElement | null>(null)
const cardHeight = ref(152)

const stageRect = ref<BoxRect>({ left: 0, top: 0, width: 340, height: 320 })
const cardLocal = ref<BoxRect>({ left: STAGE_PAD, top: STAGE_PAD + 44, width: CARD_WIDTH, height: 152 })
const anchorLocal = ref<BoxRect>({ left: STAGE_PAD + CARD_WIDTH - 36, top: STAGE_PAD, width: 36, height: 36 })

const gooPath = ref('')
const platterClipPath = ref('')
const shadowOpacity = ref(0)
const rimOpacity = ref(0)

const contentTransform = ref('translate3d(0px, 0px, 0px) scale(1)')
const contentOpacity = ref(0)
const contentBlur = ref(0)

// Single continuous Shared-Element Hero Avatar (flies smoothly from orb <-> menu header!)
const heroAvatarRect = ref<BoxRect>({ left: 0, top: 0, width: 36, height: 36 })

let rafId: number | null = null
let animStartMs = 0
let prevOpenProgress = 0
let lastOpenSnap: MorphSnapshot | null = null
let closingStart: MorphSnapshot | null = null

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

function getHeroTargetLocal(): BoxRect {
  return {
    left: cardLocal.value.left + HERO_SLOT_OFFSET_X,
    top: cardLocal.value.top + HERO_SLOT_OFFSET_Y,
    width: HERO_SLOT_SIZE,
    height: HERO_SLOT_SIZE,
  }
}

function computeGeometry() {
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
  const ch = cardHeight.value
  const cLeft = clamp(a.right - CARD_WIDTH, 12, Math.max(12, vw - CARD_WIDTH - 12))
  const cTop = Math.min(a.bottom + ANCHOR_GAP, Math.max(12, vh - ch - 16))

  const sLeft = Math.min(a.left, cLeft) - STAGE_PAD
  const sTop = Math.min(a.top, cTop) - STAGE_PAD
  const sRight = Math.max(a.right, cLeft + CARD_WIDTH) + STAGE_PAD
  const sBottom = Math.max(a.bottom, cTop + ch) + STAGE_PAD

  stageRect.value = {
    left: sLeft,
    top: sTop,
    width: sRight - sLeft,
    height: sBottom - sTop,
  }
  anchorLocal.value = {
    left: a.left - sLeft,
    top: a.top - sTop,
    width: a.width,
    height: a.height,
  }
  cardLocal.value = {
    left: cLeft - sLeft,
    top: cTop - sTop,
    width: CARD_WIDTH,
    height: ch,
  }
}

function evalOpenFrame(timeSec: number): MorphSnapshot {
  const anchor = anchorLocal.value
  const card = cardLocal.value
  const aCenter = rectCenter(anchor)
  const cCenter = rectCenter(card)
  const heroTarget = getHeroTargetLocal()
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
  const radius = Math.max(0, Math.min(height / 2, corners) * scale)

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
  const card = cardLocal.value
  const snap = evalOpenFrame(timeSec)
  lastOpenSnap = snap

  const settled = clamp(snap.progress, 0, 1)
  gooPath.value = buildLiquidGooPath(snap.platter, snap.radius, snap.droplet, DROPLET_BLEND, 5.5)
  platterClipPath.value = roundedRectPath(snap.platter, snap.radius)
  shadowOpacity.value = settled
  rimOpacity.value = clamp(settled * 1.15, 0, 1)

  const contentScale = snap.platter.width / card.width
  const pCenter = rectCenter(snap.platter)
  const tx = pCenter.x - (card.width * contentScale) / 2
  const ty = pCenter.y - (card.height * contentScale) / 2
  contentTransform.value = `translate3d(${tx.toFixed(2)}px, ${ty.toFixed(2)}px, 0px) scale(${contentScale.toFixed(4)})`
  contentOpacity.value = settled
  contentBlur.value = Math.hypot(
    OPEN_CONTENT_BLUR * (1 - settled),
    OPEN_BLUR_BUMP * riseAndFall(timeSec, 0.069, 2.1)
  )

  heroAvatarRect.value = snap.heroAvatar

  const cornerResidual = cornersSpring.x(Math.max(0, timeSec - CORNERS_DELAY))
  return { progress: snap.progress, cornerResidual }
}

function applySettledOpen() {
  const card = cardLocal.value
  gooPath.value = roundedRectPath(card, CARD_RADIUS)
  platterClipPath.value = gooPath.value
  shadowOpacity.value = 1
  rimOpacity.value = 1
  contentTransform.value = `translate3d(${card.left.toFixed(2)}px, ${card.top.toFixed(2)}px, 0px) scale(1)`
  contentOpacity.value = 1
  contentBlur.value = 0
  heroAvatarRect.value = getHeroTargetLocal()
}

function applyReturnFrame(timeSec: number) {
  const anchor = anchorLocal.value
  const card = cardLocal.value
  const aCenter = rectCenter(anchor)
  const heroTarget = getHeroTargetLocal()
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
  const platterRadius = Math.max(0, lerp(start.radius, from.width / 2, progress) * scale)

  const droplet = rectFromCenter(
    lerp(fromDropletCenter.x, aCenter.x, progress),
    lerp(fromDropletCenter.y, aCenter.y, progress) - away * lift * ringing,
    Math.max(1, lerp(start.droplet.width, anchor.width, progress)),
    Math.max(1, lerp(start.droplet.height, anchor.height, progress))
  )

  const absorbed = easeInOutSine((timeSec / DISMISS_DURATION - 0.62) / 0.32)
  const blend = DROPLET_BLEND * Math.min(1, timeSec / 0.05) * (1 - absorbed)

  gooPath.value = buildLiquidGooPath(platter, platterRadius, droplet, blend, 5.5)
  platterClipPath.value = roundedRectPath(platter, platterRadius)

  const remaining = clamp(1 - progress, 0, 1)
  shadowOpacity.value = remaining
  rimOpacity.value = clamp(0.42 + remaining * 0.58, 0, 1)

  // Menu text swiftly dissolves out while the hero avatar flies home into the top-right orb!
  const reveal = clamp(start.progress, 0, 1) * (1 - easeOutQuad(timeSec / DROPLET_CONTENT_OUT))
  const contentScale = platter.width / card.width
  const pCenter = rectCenter(platter)
  const tx = pCenter.x - (card.width * contentScale) / 2
  const ty = pCenter.y - (card.height * contentScale) / 2
  contentTransform.value = `translate3d(${tx.toFixed(2)}px, ${ty.toFixed(2)}px, 0px) scale(${contentScale.toFixed(4)})`
  contentOpacity.value = reveal
  contentBlur.value = OPEN_CONTENT_BLUR * (1 - reveal)

  // Shared-Element Hero Avatar rides smoothly back to top-right orb with subtle upward rebound lift!
  heroAvatarRect.value = rectFromCenter(
    lerp(fromHeroCenter.x, aCenter.x, progress),
    lerp(fromHeroCenter.y, aCenter.y, progress) - away * lift * 0.55 * ringing,
    Math.max(1, lerp(start.heroAvatar.width, anchor.width, progress)),
    Math.max(1, lerp(start.heroAvatar.height, anchor.height, progress))
  )
}

async function startOpen() {
  stopLoop()
  mounted.value = true
  settledOpen.value = false
  emit('morph-change', true)
  await nextTick()
  if (measureRef.value) {
    cardHeight.value = Math.max(132, Math.ceil(measureRef.value.offsetHeight))
  }
  computeGeometry()

  if (prefersReducedMotion()) {
    phase.value = 'open'
    settledOpen.value = true
    applySettledOpen()
    return
  }

  phase.value = 'opening'
  animStartMs = performance.now()
  prevOpenProgress = 0
  applyOpenFrame(0.001)

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    const { progress, cornerResidual } = applyOpenFrame(t)
    const vel = Math.abs(progress - prevOpenProgress)
    prevOpenProgress = progress

    // Wait for BOTH springs to converge naturally (no abrupt tail freeze!)
    const naturallySettled =
      t >= OPEN_MIN_DURATION &&
      Math.abs(progress - 1) < 0.0008 &&
      vel < 0.0006 &&
      Math.abs(cornerResidual) < 0.0025

    if (naturallySettled || t >= OPEN_MAX_DURATION) {
      applySettledOpen()
      phase.value = 'open'
      settledOpen.value = true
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
  settledOpen.value = false

  if (prefersReducedMotion()) {
    phase.value = 'idle'
    mounted.value = false
    emit('morph-change', false)
    return
  }

  closingStart = phase.value === 'opening' && lastOpenSnap ? lastOpenSnap : null
  phase.value = 'closing'
  animStartMs = performance.now()
  applyReturnFrame(0.001)

  const tick = (now: number) => {
    const t = (now - animStartMs) / 1000
    if (t >= DISMISS_DURATION) {
      phase.value = 'idle'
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
  if (menuCardRef.value && target && menuCardRef.value.contains(target)) {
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
  computeGeometry()
  if (phase.value === 'open') {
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
  if (measureRef.value) {
    cardHeight.value = Math.max(132, Math.ceil(measureRef.value.offsetHeight))
    computeGeometry()
    if (phase.value === 'open') {
      applySettledOpen()
    }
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

const stageBoxStyle = computed(() => ({
  left: `${stageRect.value.left}px`,
  top: `${stageRect.value.top}px`,
  width: `${stageRect.value.width}px`,
  height: `${stageRect.value.height}px`,
}))

const glassLayerStyle = computed(() => {
  if (settledOpen.value) {
    return {
      left: `${cardLocal.value.left}px`,
      top: `${cardLocal.value.top}px`,
      width: `${cardLocal.value.width}px`,
      height: `${cardLocal.value.height}px`,
      borderRadius: `${CARD_RADIUS}px`,
      clipPath: 'none',
    }
  }
  return {
    left: '0px',
    top: '0px',
    width: `${stageRect.value.width}px`,
    height: `${stageRect.value.height}px`,
    borderRadius: '0px',
    clipPath: gooPath.value ? `path("${gooPath.value}")` : 'none',
  }
})

const contentClipStyle = computed(() => ({
  clipPath: settledOpen.value
    ? 'none'
    : platterClipPath.value
      ? `path("${platterClipPath.value}")`
      : 'none',
}))

const menuInnerStyle = computed(() => ({
  width: `${CARD_WIDTH}px`,
  transform: contentTransform.value,
  opacity: contentOpacity.value,
  filter: contentBlur.value > 0.08 ? `blur(${contentBlur.value.toFixed(2)}px)` : 'none',
  pointerEvents: phase.value === 'open' || phase.value === 'opening' ? ('auto' as const) : ('none' as const),
}))

const heroAvatarStyle = computed(() => ({
  left: `${heroAvatarRect.value.left.toFixed(2)}px`,
  top: `${heroAvatarRect.value.top.toFixed(2)}px`,
  width: `${heroAvatarRect.value.width.toFixed(2)}px`,
  height: `${heroAvatarRect.value.height.toFixed(2)}px`,
}))
</script>

<template>
  <Teleport to="body">
    <div v-if="mounted" class="liquid-morph-viewport">
      <!-- Hidden natural-height measurer matching real menu structure -->
      <div ref="measureRef" class="morph-measurer" aria-hidden="true">
        <div class="morph-user-stub" />
        <div class="morph-sep" />
        <div class="morph-item-stub" />
        <div v-if="hasAdminUpdate" class="morph-item-stub" />
        <div class="morph-item-stub" />
      </div>

      <div class="liquid-morph-stage" :style="stageBoxStyle">
        <!-- 1. Outer ambient shadow cast ONLY outside the glass silhouette -->
        <svg
          v-if="!settledOpen && gooPath"
          class="morph-svg-shadow"
          :viewBox="`0 0 ${stageRect.width} ${stageRect.height}`"
          :style="{ opacity: shadowOpacity }"
          aria-hidden="true"
        >
          <path :d="gooPath" class="morph-shadow-path" />
        </svg>

        <!-- 2. High-transparency Frosted Glass surface clipped to exact SDF silhouette -->
        <div
          class="morph-glass-pane"
          :class="{ settled: settledOpen }"
          :style="glassLayerStyle"
          aria-hidden="true"
        />

        <!-- 3. Subtle frosted glass rim trace during morph -->
        <svg
          v-if="!settledOpen && gooPath"
          class="morph-svg-rim"
          :viewBox="`0 0 ${stageRect.width} ${stageRect.height}`"
          :style="{ opacity: rimOpacity }"
          aria-hidden="true"
        >
          <defs>
            <linearGradient id="nfr-glass-rim-grad" x1="0%" y1="0%" x2="100%" y2="100%">
              <stop offset="0%" stop-color="var(--nfr-glass-rim-hi)" />
              <stop offset="48%" stop-color="var(--nfr-glass-rim-mid)" />
              <stop offset="100%" stop-color="var(--nfr-glass-rim-lo)" />
            </linearGradient>
          </defs>
          <path :d="gooPath" fill="none" stroke="url(#nfr-glass-rim-grad)" stroke-width="1" />
        </svg>

        <!-- 4. Menu Content (Avatar+Username header, User Profile, Logout) -->
        <div class="morph-content-clip" :style="contentClipStyle">
          <div
            ref="menuCardRef"
            class="avatar-popover morph-menu-card"
            :class="{ expanded: settledOpen }"
            :style="menuInnerStyle"
            role="menu"
            aria-label="账号选项"
          >
            <!-- Identity Header: left slot reserved for the flying Hero Avatar -->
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

        <!-- 5. Continuous Shared-Element Hero Avatar (flies top-right orb <-> menu header!) -->
        <div class="morph-hero-avatar" :style="heroAvatarStyle" aria-hidden="true">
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

.morph-measurer {
  position: fixed;
  top: -9999px;
  left: -9999px;
  width: 152px;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  visibility: hidden;
  pointer-events: none;
}

.morph-user-stub {
  height: 42px;
}

.morph-item-stub {
  height: 36px;
}

.liquid-morph-stage {
  position: fixed;
  pointer-events: none;
}

.morph-svg-shadow,
.morph-svg-rim {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  overflow: visible;
  pointer-events: none;
}

.morph-svg-shadow {
  filter: var(--nfr-glass-drop-shadow);
}

.morph-shadow-path {
  fill: var(--nfr-glass-shadow-mask);
}

/* Authentic FlClash Low-Blur Translucent Frosted Glass + Micro-Grain */
/* NOTE: Never set will-change: clip-path here! On mobile Chromium it creates an
   isolated compositor root that breaks backdrop-filter sampling of the page behind it. */
.morph-glass-pane {
  position: absolute;
  pointer-events: none;
  background: var(--nfr-liquid-menu-bg);
  backdrop-filter: blur(var(--nfr-glass-menu-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  -webkit-backdrop-filter: blur(var(--nfr-glass-menu-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
}

.morph-glass-pane::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background-image: var(--nfr-frost-grain);
  opacity: var(--nfr-frost-grain-opacity);
  pointer-events: none;
}

.morph-glass-pane.settled {
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 0 0 0.5px var(--nfr-glass-outer-stroke),
    var(--nfr-glass-shadow);
}

/* Continuous Shared-Element Hero Avatar */
.morph-hero-avatar {
  position: absolute;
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
  will-change: left, top, width, height;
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

.morph-content-clip {
  position: absolute;
  inset: 0;
  z-index: 2;
  pointer-events: none;
}

.morph-menu-card {
  position: absolute;
  top: 0;
  left: 0;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  transform-origin: top left;
  will-change: transform, opacity, filter;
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
