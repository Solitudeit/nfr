<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CloudDownloadOutline, LogOutOutline, PersonOutline } from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useUpdateStore } from '@/stores/update'

export interface OrbAnchor {
  top: number
  right: number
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

// Keeps the teleported morph shell mounted through the retract animation so the
// menu cleanly pinches all the way back into the 36x36 circular avatar orb.
const mounted = ref(false)
const expanded = ref(false)
const menuMeasureRef = ref<HTMLElement | null>(null)
const shellRef = ref<HTMLElement | null>(null)
const measuredHeight = ref(98)

let closeTimer: number | null = null
let raf1: number | null = null
let raf2: number | null = null

const MENU_WIDTH = 172

const hasAdminUpdate = computed(
  () => authStore.isAdmin && (updateStore.hasUpdate || updateStore.upgrading)
)

const orbSize = computed(() => props.anchor?.width || 36)

const shellStyle = computed(() => {
  const top = props.anchor ? props.anchor.top : 10
  const right = props.anchor ? props.anchor.right : 14
  const size = orbSize.value
  return {
    top: `${Math.round(top)}px`,
    right: `${Math.round(right)}px`,
    width: `${expanded.value ? MENU_WIDTH : size}px`,
    height: `${expanded.value ? measuredHeight.value : size}px`,
    borderRadius: `${expanded.value ? 18 : Math.ceil(size / 2)}px`,
  }
})

function clearTimers() {
  if (closeTimer !== null) {
    window.clearTimeout(closeTimer)
    closeTimer = null
  }
  if (raf1 !== null) {
    window.cancelAnimationFrame(raf1)
    raf1 = null
  }
  if (raf2 !== null) {
    window.cancelAnimationFrame(raf2)
    raf2 = null
  }
}

async function openMorph() {
  clearTimers()
  mounted.value = true
  emit('morph-change', true)
  expanded.value = false
  await nextTick()
  if (menuMeasureRef.value) {
    measuredHeight.value = Math.max(88, Math.ceil(menuMeasureRef.value.offsetHeight))
  }
  // Wait two animation frames so the browser commits the initial 36x36 orb state
  // before springing smoothly into the Liquid Glass popover menu.
  raf1 = window.requestAnimationFrame(() => {
    raf2 = window.requestAnimationFrame(() => {
      expanded.value = true
    })
  })
}

function closeMorph() {
  clearTimers()
  if (!mounted.value) return
  expanded.value = false
  closeTimer = window.setTimeout(() => {
    mounted.value = false
    emit('morph-change', false)
    closeTimer = null
  }, 230)
}

function onPointerDownOutside(ev: PointerEvent) {
  if (!props.show) return
  const target = ev.target as Node | null
  if (shellRef.value && target && shellRef.value.contains(target)) {
    return
  }
  // Clicking the underlying avatar button itself is handled by its own click toggle.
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

watch(
  () => props.show,
  (val) => {
    if (val) {
      void openMorph()
    } else {
      closeMorph()
    }
  },
  { immediate: true }
)

watch(hasAdminUpdate, async () => {
  if (!mounted.value) return
  await nextTick()
  if (menuMeasureRef.value) {
    measuredHeight.value = Math.max(88, Math.ceil(menuMeasureRef.value.offsetHeight))
  }
})

onMounted(() => {
  document.addEventListener('pointerdown', onPointerDownOutside, true)
  document.addEventListener('keydown', onKeyDown)
})

onBeforeUnmount(() => {
  clearTimers()
  document.removeEventListener('pointerdown', onPointerDownOutside, true)
  document.removeEventListener('keydown', onKeyDown)
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="mounted"
      ref="shellRef"
      class="avatar-popover avatar-morph-shell"
      :class="{ expanded }"
      :style="shellStyle"
      role="menu"
      aria-label="账号选项"
    >
      <!-- Collapsed Orb Face: cross-dissolves seamlessly with the avatar trigger -->
      <div class="morph-orb-face" aria-hidden="true">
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

      <!-- Expanded Liquid Glass Menu Items -->
      <div ref="menuMeasureRef" class="morph-menu-list">
        <button
          type="button"
          class="morph-item"
          role="menuitem"
          @click="emit('go-profile')"
        >
          <span class="morph-item-icon">
            <NIcon :size="16"><PersonOutline /></NIcon>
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
            <NIcon :size="16"><CloudDownloadOutline /></NIcon>
          </span>
          <span class="morph-item-label">
            {{ updateStore.upgrading ? `正在升级 ${updateStore.upgradeProgress.percent}%` : '发现新版本' }}
          </span>
          <span class="morph-item-dot" aria-hidden="true" />
        </button>

        <div class="morph-sep" />

        <button
          type="button"
          class="morph-item danger"
          role="menuitem"
          @click="emit('logout')"
        >
          <span class="morph-item-icon">
            <NIcon :size="16"><LogOutOutline /></NIcon>
          </span>
          <span class="morph-item-label">退出登录</span>
        </button>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
/* True in-place Liquid Glass orb -> popover menu morph (zero dark scrim) */
.avatar-morph-shell {
  position: fixed;
  z-index: 1600;
  overflow: hidden;
  transform-origin: top right;
  background: var(--nfr-glass-bg-strong);
  backdrop-filter: blur(24px) saturate(190%);
  -webkit-backdrop-filter: blur(24px) saturate(190%);
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 4px 12px -4px rgba(15, 23, 42, 0.16);
  transition:
    width 220ms cubic-bezier(0.32, 0.72, 0, 1),
    height 220ms cubic-bezier(0.32, 0.72, 0, 1),
    border-radius 220ms cubic-bezier(0.32, 0.72, 0, 1),
    box-shadow 200ms var(--nfr-ease-out);
  will-change: width, height, border-radius;
}

.avatar-morph-shell.expanded {
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    var(--nfr-glass-shadow);
  transition:
    width 350ms cubic-bezier(0.22, 1.18, 0.36, 1),
    height 370ms cubic-bezier(0.22, 1.16, 0.36, 1),
    border-radius 320ms var(--nfr-ease-out),
    box-shadow 280ms var(--nfr-ease-out);
}

/* Orb avatar face inside the morphing shell */
.morph-orb-face {
  position: absolute;
  top: 0;
  right: 0;
  width: 36px;
  height: 36px;
  padding: 2px;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  opacity: 1;
  filter: blur(0px);
  transform: scale(1);
  transition:
    opacity 150ms var(--nfr-ease-out) 60ms,
    filter 150ms var(--nfr-ease-out) 60ms,
    transform 180ms var(--nfr-ease-out) 40ms;
}

.avatar-morph-shell.expanded .morph-orb-face {
  opacity: 0;
  filter: blur(5px);
  transform: scale(0.7);
  transition:
    opacity 100ms var(--nfr-ease-in),
    filter 110ms var(--nfr-ease-in),
    transform 120ms var(--nfr-ease-in);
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

/* Menu items optically focus in as the glass container blooms outward */
.morph-menu-list {
  width: 172px;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  opacity: 0;
  filter: blur(6px);
  transform: scale(0.84) translate(10px, -6px);
  transform-origin: top right;
  pointer-events: none;
  transition:
    opacity 95ms var(--nfr-ease-in),
    filter 100ms var(--nfr-ease-in),
    transform 115ms var(--nfr-ease-in);
}

.avatar-morph-shell.expanded .morph-menu-list {
  opacity: 1;
  filter: blur(0px);
  transform: scale(1) translate(0, 0);
  pointer-events: auto;
  transition:
    opacity 200ms var(--nfr-ease-out) 65ms,
    filter 210ms var(--nfr-ease-out) 65ms,
    transform 290ms cubic-bezier(0.22, 1.12, 0.36, 1) 45ms;
}

.morph-item {
  width: 100%;
  min-height: 38px;
  padding: 0 11px;
  border: none;
  border-radius: 12px;
  background: transparent;
  color: var(--nfr-text);
  font-size: 13.5px;
  font-weight: 500;
  font-family: inherit;
  display: flex;
  align-items: center;
  gap: 9px;
  cursor: pointer;
  text-align: left;
  -webkit-tap-highlight-color: transparent;
  transition:
    background-color 140ms var(--nfr-ease-out),
    color 140ms var(--nfr-ease-out),
    transform 200ms var(--nfr-ease-spring);
}

.morph-item:hover {
  background: var(--nfr-glass-pill-active);
}

.morph-item:active {
  transform: scale(0.955);
  transition-duration: 85ms;
}

.morph-item-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  opacity: 0.86;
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
  margin: 3px 8px;
  background: var(--nfr-glass-border);
}
</style>
