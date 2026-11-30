<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NButton,
  NIcon,
  NLayout,
  NLayoutContent,
  NLayoutHeader,
  NLayoutSider,
  NMenu,
  useMessage,
  type MenuOption,
} from 'naive-ui'
import {
  AddCircle,
  AddCircleOutline,
  MoonOutline,
  Person,
  PersonOutline,
  Settings,
  SettingsOutline,
  Speedometer,
  SpeedometerOutline,
  SunnyOutline,
  SwapHorizontal,
  SwapHorizontalOutline,
} from '@vicons/ionicons5'
import { useAuthStore } from '@/stores/auth'
import { useDashboardStore } from '@/stores/dashboard'
import { useThemeStore } from '@/stores/theme'
import { useUpdateStore } from '@/stores/update'
import AvatarMorphMenu, { type OrbAnchor } from '@/components/AvatarMorphMenu.vue'
import UpdateModal from '@/components/UpdateModal.vue'
import DbSetupModal from '@/components/DbSetupModal.vue'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const authStore = useAuthStore()
const dashStore = useDashboardStore()
const themeStore = useThemeStore()
const updateStore = useUpdateStore()

const collapsed = ref(false)
const winWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1280)
const isDesktop = computed(() => winWidth.value >= 1024)

const avatarMenuOpen = ref(false)
const avatarMorphActive = ref(false)
const avatarAnchor = ref<OrbAnchor | null>(null)
const avatarBtnRef = ref<HTMLElement | null>(null)

const userInitial = computed(() => {
  const name = authStore.user?.username?.trim() || 'U'
  return name.slice(0, 1).toUpperCase()
})

const avatarStatusTone = computed<'update' | 'warn' | 'ok'>(() => {
  if (authStore.isAdmin && (updateStore.hasUpdate || updateStore.upgrading)) return 'update'
  const hasAbnormal = dashStore.tunnels.some(
    (t) => t.enabled && (!t.online || t.target_down || t.quota_paused)
  )
  if (hasAbnormal || dashStore.connectionState === 'disconnected') return 'warn'
  return 'ok'
})

function onResize() {
  winWidth.value = window.innerWidth
  if (avatarMenuOpen.value) {
    refreshAnchor()
  }
}

function refreshAnchor() {
  const el = avatarBtnRef.value
  if (!el) return
  const r = el.getBoundingClientRect()
  avatarAnchor.value = {
    top: r.top,
    left: r.left,
    right: r.right,
    bottom: r.bottom,
    width: r.width,
    height: r.height,
  }
}

onMounted(() => {
  window.addEventListener('resize', onResize, { passive: true })
  dashStore.startRealtime()
  if (authStore.isAdmin) {
    void updateStore.fetchStatus(true)
    const upgradedVer = updateStore.consumeUpgradedNotice()
    if (upgradedVer) {
      message.success(`更新完毕，当前版本 ${upgradedVer}`, { duration: 4000 })
    }
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  dashStore.stopRealtime()
})

function renderIcon(comp: unknown) {
  return () => h(NIcon, null, { default: () => h(comp as never) })
}

const menuOptions = computed<MenuOption[]>(() => {
  const items: MenuOption[] = [
    { label: '仪表盘', key: 'dashboard', icon: renderIcon(SpeedometerOutline) },
    { label: '创建隧道', key: 'create', icon: renderIcon(AddCircleOutline) },
    { label: '隧道管理', key: 'tunnels', icon: renderIcon(SwapHorizontalOutline) },
  ]
  if (authStore.isAdmin) {
    items.push({
      label: () =>
        h('span', { class: 'menu-label-wrap' }, [
          h('span', null, '系统设置'),
          updateStore.hasUpdate ? h('span', { class: 'nav-update-dot', title: '发现新版本' }) : null,
        ]),
      key: 'settings',
      icon: renderIcon(SettingsOutline),
    })
  }
  return items
})

// Symmetric 4-button floating glass Dock:
// Admin: 仪表盘 / 创建隧道 / 隧道管理 / 系统设置
// User:  仪表盘 / 创建隧道 / 隧道管理 / 用户资料
const bottomNavItems = computed(() => {
  const base = [
    { key: 'dashboard', label: '仪表盘', icon: SpeedometerOutline, activeIcon: Speedometer },
    { key: 'create', label: '创建隧道', icon: AddCircleOutline, activeIcon: AddCircle },
    { key: 'tunnels', label: '隧道管理', icon: SwapHorizontalOutline, activeIcon: SwapHorizontal },
  ]
  if (authStore.isAdmin) {
    base.push({ key: 'settings', label: '系统设置', icon: SettingsOutline, activeIcon: Settings })
  } else {
    base.push({ key: 'profile', label: '用户资料', icon: PersonOutline, activeIcon: Person })
  }
  return base
})

const activeKey = computed(() => {
  const name = String(route.name || 'dashboard')
  if (name === 'user-detail') return 'settings'
  return name
})

const activeDockIndex = computed(() =>
  bottomNavItems.value.findIndex((item) => item.key === activeKey.value)
)

const pageTitle = computed(() => String(route.meta.title || '仪表盘'))

function handleSelectNav(key: string) {
  if (route.name !== key) {
    void router.push({ name: key })
  }
}

function toggleAvatarMenu() {
  if (!avatarMenuOpen.value) {
    refreshAnchor()
    avatarMenuOpen.value = true
  } else {
    avatarMenuOpen.value = false
  }
}

function goProfile() {
  avatarMenuOpen.value = false
  if (route.name !== 'profile') {
    void router.push({ name: 'profile' })
  }
}

function openUpdateFromMenu() {
  avatarMenuOpen.value = false
  updateStore.openModal()
}

async function handleLogout() {
  avatarMenuOpen.value = false
  dashStore.reset()
  await authStore.logout()
  message.success('已退出登录')
  await router.replace({ name: 'login' })
}
</script>

<template>
  <NLayout :has-sider="isDesktop" class="app-shell">
    <NLayoutSider
      v-if="isDesktop"
      bordered
      collapse-mode="width"
      :collapsed-width="64"
      :width="216"
      :collapsed="collapsed"
      show-trigger="arrow-circle"
      class="app-sider"
      @collapse="collapsed = true"
      @expand="collapsed = false"
    >
      <div class="sider-brand" :class="{ collapsed }">
        <div class="brand-mark">
          <img v-if="themeStore.isDark" src="/logo-dark.png" alt="NFR" class="brand-logo-img" />
          <img v-else src="/logo.png" alt="NFR" class="brand-logo-img" />
        </div>
        <div v-if="!collapsed" class="brand-text">
          <div class="brand-name">NFR 控制台</div>
          <div class="brand-sub nfr-mono">{{ dashStore.info?.name || '本机节点' }}</div>
        </div>
      </div>
      <nav aria-label="主导航" class="sider-nav">
        <NMenu
          :value="activeKey"
          :collapsed="collapsed"
          :collapsed-width="64"
          :collapsed-icon-size="20"
          :options="menuOptions"
          @update:value="handleSelectNav"
        />
      </nav>
    </NLayoutSider>

    <NLayout class="app-main-wrap">
      <NLayoutHeader bordered class="app-header" :class="{ mobile: !isDesktop }">
        <header class="header-inner">
          <div class="header-left">
            <span v-if="!isDesktop" class="brand-mark small">
              <img v-if="themeStore.isDark" src="/logo-dark.png" alt="NFR" class="brand-logo-img" />
              <img v-else src="/logo.png" alt="NFR" class="brand-logo-img" />
            </span>
            <Transition name="nfr-title" mode="out-in">
              <span :key="pageTitle" class="header-title">{{ pageTitle }}</span>
            </Transition>
          </div>

          <div class="header-right">
            <NButton
              quaternary
              circle
              class="icon-btn theme-shift-btn"
              :aria-label="themeStore.isDark ? '切换为浅色模式' : '切换为深色模式'"
              @click="themeStore.toggleDark()"
            >
              <template #icon>
                <Transition name="nfr-icon-swap" mode="out-in">
                  <NIcon :key="themeStore.isDark ? 'sun' : 'moon'" :size="18">
                    <SunnyOutline v-if="themeStore.isDark" />
                    <MoonOutline v-else />
                  </NIcon>
                </Transition>
              </template>
            </NButton>

            <div class="avatar-orb-wrap">
              <button
                ref="avatarBtnRef"
                type="button"
                class="avatar-trigger"
                :class="{ active: avatarMenuOpen, morphed: avatarMorphActive }"
                aria-label="用户菜单"
                :aria-expanded="avatarMenuOpen"
                aria-haspopup="menu"
                @click.stop="toggleAvatarMenu"
              >
                <span class="avatar-inner">
                  <img
                    v-if="authStore.user?.has_avatar && authStore.user?.avatar_url"
                    :src="authStore.user.avatar_url"
                    :alt="authStore.user.username"
                    class="avatar-img"
                  />
                  <span v-else class="avatar-fallback">{{ userInitial }}</span>
                </span>
                <span
                  class="avatar-status-dot"
                  :class="avatarStatusTone"
                  aria-hidden="true"
                />
              </button>
            </div>
          </div>
        </header>
      </NLayoutHeader>

      <NLayoutContent class="app-content" :class="{ 'has-bottom-nav': !isDesktop }">
        <main class="content-container">
          <router-view v-slot="{ Component, route: currentRoute }">
            <Transition
              :name="themeStore.pageTransition === 'fade' ? 'nfr-page-fade' : 'nfr-page'"
              mode="out-in"
            >
              <component :is="Component" :key="currentRoute.path" />
            </Transition>
          </router-view>
        </main>
      </NLayoutContent>
    </NLayout>

    <!-- Frosted Glass Mobile Navigation (Floating Capsule Dock / Classic Docked Bar) -->
    <nav
      v-if="!isDesktop"
      class="mobile-bottom-nav"
      :class="{ docked: !themeStore.floatingDock }"
      :style="{
        gridTemplateColumns: `repeat(${bottomNavItems.length}, minmax(0, 1fr))`,
        '--dock-count': String(bottomNavItems.length),
        '--dock-idx': String(Math.max(0, activeDockIndex)),
        '--dock-visible': activeDockIndex >= 0 ? '1' : '0',
      }"
      aria-label="底部导航"
    >
      <span class="dock-slider" aria-hidden="true" />
      <button
        v-for="item in bottomNavItems"
        :key="item.key"
        type="button"
        class="bottom-tab"
        :class="{ active: activeKey === item.key }"
        :aria-current="activeKey === item.key ? 'page' : undefined"
        @click="handleSelectNav(item.key)"
      >
        <span class="bottom-tab-icon">
          <NIcon :size="20">
            <component :is="activeKey === item.key ? item.activeIcon : item.icon" />
          </NIcon>
          <span
            v-if="item.key === 'settings' && updateStore.hasUpdate"
            class="bottom-update-dot"
            aria-label="发现新版本"
          />
        </span>
        <span class="bottom-tab-label">{{ item.label }}</span>
      </button>
    </nav>

    <AvatarMorphMenu
      :show="avatarMenuOpen"
      :anchor="avatarAnchor"
      :user-initial="userInitial"
      @close="avatarMenuOpen = false"
      @morph-change="avatarMorphActive = $event"
      @go-profile="goProfile"
      @open-update="openUpdateFromMenu"
      @logout="handleLogout"
    />
    <UpdateModal v-if="authStore.isAdmin" />
    <DbSetupModal />
  </NLayout>
</template>

<style scoped>
.app-shell {
  min-height: 100vh;
  background: var(--nfr-canvas);
}

.app-sider {
  position: sticky;
  top: 0;
  height: 100vh;
  background: var(--nfr-surface) !important;
}

.sider-nav {
  padding: 6px 4px;
}

.sider-brand {
  height: 56px;
  padding: 0 16px;
  display: flex;
  align-items: center;
  gap: 10px;
  border-bottom: 1px solid var(--nfr-border);
}

.sider-brand.collapsed {
  justify-content: center;
  padding: 0;
}

.brand-mark {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: var(--nfr-logo-bg);
  border: 1px solid var(--nfr-logo-border);
  padding: 3px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  overflow: hidden;
  transition:
    background-color var(--nfr-dur-base) var(--nfr-ease-out),
    border-color var(--nfr-dur-base) var(--nfr-ease-out);
}

.brand-mark.small {
  width: 28px;
  height: 28px;
  padding: 2px;
  border-radius: 8px;
}

.brand-logo-img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
}

.brand-text {
  overflow: hidden;
}

.brand-name {
  font-size: 14px;
  font-weight: 600;
  line-height: 1.25;
  color: var(--nfr-text);
  white-space: nowrap;
}

.brand-sub {
  font-size: 11px;
  color: var(--nfr-text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.app-main-wrap {
  min-height: 100vh;
  background: var(--nfr-canvas);
}

/* Frosted Glass Sticky Header (low blur so scrolled text refracts visibly) */
.app-header {
  position: sticky;
  top: 0;
  z-index: 25;
  height: 56px;
  padding: 0 24px;
  background: var(--nfr-glass-bg) !important;
  backdrop-filter: blur(var(--nfr-glass-dock-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  -webkit-backdrop-filter: blur(var(--nfr-glass-dock-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  border-bottom: 1px solid var(--nfr-glass-border) !important;
  box-shadow: inset 0 -1px 0 var(--nfr-glass-outer-stroke);
}

.app-header::before {
  content: '';
  position: absolute;
  inset: 0;
  background-image: var(--nfr-frost-grain);
  opacity: var(--nfr-frost-grain-opacity);
  pointer-events: none;
}

.app-header.mobile {
  height: 52px;
  padding: 0 14px;
}

.header-inner {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.header-left {
  display: flex;
  align-items: center;
  gap: 10px;
  overflow: hidden;
}

.header-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--nfr-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.header-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.icon-btn {
  width: 36px;
  height: 36px;
}

.theme-shift-btn {
  margin-right: 2px;
}

/* Top-Right Avatar Orb (triggers 3D AvatarDeck) */
.avatar-orb-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
}

.avatar-trigger {
  position: relative;
  width: 36px;
  height: 36px;
  padding: 2px;
  border-radius: 50%;
  border: 1.5px solid var(--nfr-glass-border);
  background: var(--nfr-glass-bg-pill);
  backdrop-filter: blur(12px) saturate(160%);
  -webkit-backdrop-filter: blur(12px) saturate(160%);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 4px 12px -4px rgba(15, 23, 42, 0.16);
  color: var(--nfr-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition:
    border-color 200ms var(--nfr-ease-out),
    box-shadow 240ms var(--nfr-ease-out),
    transform 240ms var(--nfr-ease-spring);
}

.avatar-trigger:hover,
.avatar-trigger.active {
  border-color: var(--nfr-primary);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 0 0 3px var(--nfr-primary-soft);
}

/* FlClash ElasticPress: glass orb SWELLS outward under press before launching the droplet */
.avatar-trigger:active {
  transform: scale(1.12);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 6px 18px -4px rgba(15, 23, 42, 0.22);
  transition-duration: 110ms;
}

.avatar-trigger.morphed {
  opacity: 0;
  pointer-events: none;
  transition: opacity 40ms linear;
}

.avatar-inner {
  width: 100%;
  height: 100%;
  border-radius: 50%;
  overflow: hidden;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--nfr-primary-soft);
}

.avatar-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.avatar-fallback {
  font-size: 13.5px;
  font-weight: 700;
  line-height: 1;
  user-select: none;
}

.avatar-status-dot {
  position: absolute;
  right: -1px;
  bottom: -1px;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  border: 2px solid var(--nfr-surface);
  transition: background-color 200ms var(--nfr-ease-out);
}

.avatar-status-dot.ok {
  background: var(--nfr-online-text);
}

.avatar-status-dot.warn {
  background: var(--nfr-warn-text);
}

.avatar-status-dot.update {
  background: var(--nfr-id-text);
  box-shadow: 0 0 0 2px var(--nfr-id-bg);
}

.app-content {
  background: var(--nfr-canvas);
}

.content-container {
  max-width: 1120px;
  margin: 0 auto;
  padding: 24px;
  width: 100%;
}

.app-content.has-bottom-nav .content-container {
  padding: 16px 14px calc(116px + env(safe-area-inset-bottom));
}

/* Frosted Glass Floating Capsule Dock / Classic Docked Bar */
.mobile-bottom-nav {
  position: fixed;
  left: 50%;
  transform: translateX(-50%);
  bottom: calc(12px + env(safe-area-inset-bottom));
  width: min(calc(100vw - 24px), 420px);
  z-index: 30;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  padding: 5px;
  border-radius: 999px;
  background: var(--nfr-glass-bg-pill);
  backdrop-filter: blur(var(--nfr-glass-dock-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  -webkit-backdrop-filter: blur(var(--nfr-glass-dock-blur)) saturate(var(--nfr-glass-sat))
    brightness(var(--nfr-liquid-brightness));
  border: 1px solid var(--nfr-glass-border);
  box-shadow:
    inset 0 1px 0 var(--nfr-glass-highlight),
    0 0 0 0.5px var(--nfr-glass-outer-stroke),
    var(--nfr-glass-dock-shadow);
  overflow: hidden;
}

.mobile-bottom-nav::before {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background-image: var(--nfr-frost-grain);
  opacity: var(--nfr-frost-grain-opacity);
  pointer-events: none;
}

.mobile-bottom-nav.docked {
  left: 0;
  right: 0;
  bottom: 0;
  width: 100%;
  transform: none;
  border-radius: 0;
  border-left: none;
  border-right: none;
  border-bottom: none;
  padding: 6px 8px calc(6px + env(safe-area-inset-bottom));
  box-shadow: 0 -4px 18px -6px rgba(15, 23, 42, 0.08);
}

.mobile-bottom-nav.docked .dock-slider {
  top: 6px;
  bottom: calc(6px + env(safe-area-inset-bottom));
  left: 8px;
  width: calc((100% - 16px) / var(--dock-count, 4));
  border-radius: 12px;
}

.dock-slider {
  position: absolute;
  top: 5px;
  bottom: 5px;
  left: 5px;
  width: calc((100% - 10px) / var(--dock-count, 4));
  border-radius: 999px;
  background: var(--nfr-glass-pill-active);
  border: 1px solid var(--nfr-glass-border);
  box-shadow: inset 0 1px 0 var(--nfr-glass-highlight);
  transform: translateX(calc(var(--dock-idx, 0) * 100%));
  opacity: var(--dock-visible, 1);
  pointer-events: none;
  transition:
    transform 360ms var(--nfr-ease-dock),
    opacity 180ms var(--nfr-ease-out),
    background-color 200ms var(--nfr-ease-out);
  will-change: transform;
}

.bottom-tab {
  position: relative;
  z-index: 1;
  min-height: 48px;
  border: none;
  background: transparent;
  color: var(--nfr-text-secondary);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  padding: 4px 2px;
  cursor: pointer;
  border-radius: 999px;
  font-family: inherit;
  -webkit-tap-highlight-color: transparent;
  transition:
    color var(--nfr-dur-fast) var(--nfr-ease-out),
    transform 240ms var(--nfr-ease-spring);
}

.bottom-tab:active {
  transform: scale(0.91);
  transition-duration: 90ms;
}

.bottom-tab.active {
  color: var(--nfr-primary);
  font-weight: 600;
}

.bottom-tab-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  line-height: 1;
  transition: transform 280ms var(--nfr-ease-spring);
}

.menu-label-wrap {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.nav-update-dot,
.bottom-update-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--nfr-online-text);
  display: inline-block;
}

.bottom-update-dot {
  position: absolute;
  top: -2px;
  right: -5px;
}

.bottom-tab.active .bottom-tab-icon {
  transform: translateY(-1px) scale(1.08);
}

.bottom-tab-label {
  font-size: 10.5px;
  line-height: 1.1;
  white-space: nowrap;
}
</style>
