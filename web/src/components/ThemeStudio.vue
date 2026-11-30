<script setup lang="ts">
import { computed, ref } from 'vue'
import { NIcon } from 'naive-ui'
import {
  AddOutline,
  CheckmarkOutline,
  ColorPaletteOutline,
  ContrastOutline,
  LayersOutline,
  PhonePortraitOutline,
  SparklesOutline,
  SunnyOutline,
} from '@vicons/ionicons5'
import {
  PRIMARY_PRESETS,
  useThemeStore,
  type GlassMode,
  type PageTransitionMode,
  type ThemeMode,
} from '@/stores/theme'

const themeStore = useThemeStore()
const colorInputRef = ref<HTMLInputElement | null>(null)

const modeOptions: { value: ThemeMode; label: string }[] = [
  { value: 'system', label: '跟随系统' },
  { value: 'light', label: '浅色' },
  { value: 'dark', label: '深色' },
]

const glassOptions: { value: GlassMode; label: string; desc: string }[] = [
  { value: 'none', label: '关闭', desc: '纯净实色' },
  { value: 'standard', label: '标准磨砂', desc: '均衡通透' },
  { value: 'ultra', label: '高透磨砂', desc: '极致通透' },
]

const navOptions: { value: boolean; label: string }[] = [
  { value: true, label: '悬浮胶囊' },
  { value: false, label: '经典贴底' },
]

const transitionOptions: { value: PageTransitionMode; label: string }[] = [
  { value: 'slide', label: '柔和滑移' },
  { value: 'fade', label: '光学淡入' },
]

const accentHex = computed(() => themeStore.activeTone.color)

function openCustomPicker() {
  colorInputRef.value?.click()
}

function onCustomColorInput(ev: Event) {
  const val = (ev.target as HTMLInputElement).value
  if (val) {
    themeStore.setCustomColor(val)
  }
}
</script>

<template>
  <div class="theme-studio">
    <!-- 1. Theme Mode (FlClash PreviewChoiceGroup + MiniScreenThumb) -->
    <div class="ts-section">
      <div class="ts-head">
        <span class="ts-head-icon"><NIcon :size="16"><SunnyOutline /></NIcon></span>
        <div>
          <div class="ts-title">主题模式</div>
          <div class="ts-desc">选择界面明暗外观，配置自动保存于本机浏览器</div>
        </div>
      </div>

      <div class="ts-grid-3">
        <button
          v-for="opt in modeOptions"
          :key="opt.value"
          type="button"
          class="ts-choice"
          :class="{ active: themeStore.themeMode === opt.value }"
          @click="themeStore.setThemeMode(opt.value)"
        >
          <span class="mini-screen" :class="`mode-${opt.value}`">
            <template v-if="opt.value === 'system'">
              <span class="mini-half mini-half-light">
                <span class="mini-bar" />
                <span class="mini-card" />
                <span class="mini-card short" />
                <span class="mini-dock" :style="{ '--m-accent': accentHex }" />
              </span>
              <span class="mini-half mini-half-dark">
                <span class="mini-bar" />
                <span class="mini-card" />
                <span class="mini-card short" />
                <span class="mini-dock" :style="{ '--m-accent': accentHex }" />
              </span>
            </template>
            <template v-else>
              <span class="mini-bar" />
              <span class="mini-card" />
              <span class="mini-card short" />
              <span class="mini-dock" :style="{ '--m-accent': accentHex }" />
            </template>
          </span>
          <span class="ts-choice-label">{{ opt.label }}</span>
        </button>
      </div>
    </div>

    <!-- 2. Primary Color Swatches + Custom Color Picker -->
    <div class="ts-section">
      <div class="ts-head">
        <span class="ts-head-icon"><NIcon :size="16"><ColorPaletteOutline /></NIcon></span>
        <div>
          <div class="ts-title">主题主色</div>
          <div class="ts-desc">控制按钮、高亮指示与交互焦点主色调</div>
        </div>
      </div>

      <div class="swatch-row">
        <button
          v-for="preset in PRIMARY_PRESETS"
          :key="preset.key"
          type="button"
          class="swatch-item"
          :class="{ active: themeStore.primaryKey === preset.key }"
          :title="preset.label"
          :aria-label="preset.label"
          @click="themeStore.setPrimary(preset.key)"
        >
          <span
            class="swatch-ball"
            :style="{ backgroundColor: themeStore.isDark ? preset.dark.color : preset.light.color }"
          >
            <NIcon
              v-if="themeStore.primaryKey === preset.key"
              :size="15"
              class="swatch-check"
              :style="{ color: themeStore.isDark ? preset.dark.onPrimary : preset.light.onPrimary }"
            >
              <CheckmarkOutline />
            </NIcon>
          </span>
          <span class="swatch-name">{{ preset.label }}</span>
        </button>

        <!-- Custom color swatch -->
        <button
          type="button"
          class="swatch-item"
          :class="{ active: themeStore.primaryKey === 'custom' }"
          title="自定义颜色"
          aria-label="自定义主题颜色"
          @click="openCustomPicker"
        >
          <span
            class="swatch-ball custom-ball"
            :style="themeStore.primaryKey === 'custom' ? { background: themeStore.customColor } : undefined"
          >
            <NIcon :size="15" class="swatch-check" :style="themeStore.primaryKey === 'custom' ? { color: themeStore.activeTone.onPrimary } : undefined">
              <CheckmarkOutline v-if="themeStore.primaryKey === 'custom'" />
              <AddOutline v-else />
            </NIcon>
          </span>
          <span class="swatch-name">自定义</span>
          <input
            ref="colorInputRef"
            type="color"
            class="hidden-color-input"
            :value="themeStore.customColor"
            @input="onCustomColorInput"
          />
        </button>
      </div>
    </div>

    <!-- 3. Frosted Glass Strength (FlClash LiquidGlassItem) -->
    <div class="ts-section">
      <div class="ts-head">
        <span class="ts-head-icon"><NIcon :size="16"><LayersOutline /></NIcon></span>
        <div>
          <div class="ts-title">磨砂毛玻璃质感</div>
          <div class="ts-desc">作用于顶栏、悬浮 Dock、头像弹出菜单与弹窗抽屉</div>
        </div>
      </div>

      <div class="ts-grid-3">
        <button
          v-for="opt in glassOptions"
          :key="opt.value"
          type="button"
          class="ts-choice"
          :class="{ active: themeStore.glassMode === opt.value }"
          @click="themeStore.setGlassMode(opt.value)"
        >
          <span class="mini-screen mini-glass-demo" :class="[`glass-${opt.value}`, { dark: themeStore.isDark }]">
            <span class="demo-orb orb-a" :style="{ background: accentHex }" />
            <span class="demo-orb orb-b" />
            <span class="demo-frost-pane" />
          </span>
          <span class="ts-choice-label">{{ opt.label }}</span>
          <span class="ts-choice-sub">{{ opt.desc }}</span>
        </button>
      </div>
    </div>

    <!-- 4. Pure Black OLED & Floating Dock & Page Animation -->
    <div class="ts-two-col-groups">
      <!-- Pure Black OLED -->
      <div class="ts-section compact">
        <div class="ts-head">
          <span class="ts-head-icon"><NIcon :size="16"><ContrastOutline /></NIcon></span>
          <div>
            <div class="ts-title">深色纯黑模式</div>
            <div class="ts-desc">深色画布切换为 OLED 纯黑底色</div>
          </div>
        </div>

        <div class="ts-grid-2">
          <button
            type="button"
            class="ts-choice"
            :class="{ active: !themeStore.pureBlack }"
            @click="themeStore.setPureBlack(false)"
          >
            <span class="mini-screen mode-dark">
              <span class="mini-bar" />
              <span class="mini-card" />
              <span class="mini-dock" :style="{ '--m-accent': accentHex }" />
            </span>
            <span class="ts-choice-label">标准深色</span>
          </button>

          <button
            type="button"
            class="ts-choice"
            :class="{ active: themeStore.pureBlack }"
            @click="themeStore.setPureBlack(true)"
          >
            <span class="mini-screen mode-oled">
              <span class="mini-bar" />
              <span class="mini-card" />
              <span class="mini-dock" :style="{ '--m-accent': accentHex }" />
            </span>
            <span class="ts-choice-label">纯黑 OLED</span>
          </button>
        </div>
      </div>

      <!-- Mobile Navigation Bar Style -->
      <div class="ts-section compact">
        <div class="ts-head">
          <span class="ts-head-icon"><NIcon :size="16"><PhonePortraitOutline /></NIcon></span>
          <div>
            <div class="ts-title">移动底栏样式</div>
            <div class="ts-desc">在悬浮毛玻璃胶囊与经典贴底栏间切换</div>
          </div>
        </div>

        <div class="ts-grid-2">
          <button
            v-for="opt in navOptions"
            :key="String(opt.value)"
            type="button"
            class="ts-choice"
            :class="{ active: themeStore.floatingDock === opt.value }"
            @click="themeStore.setFloatingDock(opt.value)"
          >
            <span class="mini-screen" :class="themeStore.isDark ? 'mode-dark' : 'mode-light'">
              <span class="mini-card" />
              <span class="mini-card short" />
              <span
                class="mini-dock"
                :class="{ docked: !opt.value }"
                :style="{ '--m-accent': accentHex }"
              />
            </span>
            <span class="ts-choice-label">{{ opt.label }}</span>
          </button>
        </div>
      </div>
    </div>

    <!-- 5. Page Transition Style -->
    <div class="ts-section compact">
      <div class="ts-head">
        <span class="ts-head-icon"><NIcon :size="16"><SparklesOutline /></NIcon></span>
        <div>
          <div class="ts-title">切页过渡动效</div>
          <div class="ts-desc">切换页面时的视觉过渡风格</div>
        </div>
      </div>

      <div class="ts-grid-2 narrow">
        <button
          v-for="opt in transitionOptions"
          :key="opt.value"
          type="button"
          class="ts-choice row-pill"
          :class="{ active: themeStore.pageTransition === opt.value }"
          @click="themeStore.setPageTransition(opt.value)"
        >
          <span class="ts-choice-label">{{ opt.label }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.theme-studio {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.ts-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.ts-head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.ts-head-icon {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  background: var(--nfr-subtle);
  border: 1px solid var(--nfr-border);
  color: var(--nfr-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  margin-top: 1px;
}

.ts-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.3;
}

.ts-desc {
  font-size: 12px;
  color: var(--nfr-text-secondary);
  margin-top: 2px;
}

.ts-grid-3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.ts-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.ts-grid-2.narrow {
  max-width: 320px;
}

.ts-two-col-groups {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 18px;
}

.ts-choice {
  padding: 10px 8px 9px;
  border-radius: 14px;
  border: 1.5px solid var(--nfr-border);
  background: var(--nfr-subtle);
  color: var(--nfr-text);
  font-family: inherit;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition:
    border-color 180ms var(--nfr-ease-out),
    background-color 180ms var(--nfr-ease-out),
    box-shadow 200ms var(--nfr-ease-out),
    transform 220ms var(--nfr-ease-spring);
}

.ts-choice:hover {
  border-color: var(--nfr-primary);
}

.ts-choice:active {
  transform: scale(0.96);
  transition-duration: 90ms;
}

.ts-choice.active {
  border-color: var(--nfr-primary);
  background: var(--nfr-primary-soft);
  box-shadow: 0 0 0 1px var(--nfr-primary);
}

.ts-choice.row-pill {
  padding: 10px 14px;
  border-radius: 11px;
  justify-content: center;
}

.ts-choice-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--nfr-text);
  line-height: 1.2;
}

.ts-choice-sub {
  font-size: 11px;
  color: var(--nfr-text-secondary);
  margin-top: -4px;
}

/* FlClash-inspired MiniScreenThumb */
.mini-screen {
  position: relative;
  width: 100%;
  max-width: 104px;
  height: 64px;
  border-radius: 10px;
  padding: 6px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  gap: 4px;
  border: 1px solid rgba(128, 128, 140, 0.22);
}

.mini-screen.mode-light {
  background: #f4f6fa;
}

.mini-screen.mode-dark {
  background: #12151e;
}

.mini-screen.mode-oled {
  background: #000000;
}

.mini-screen.mode-system {
  padding: 0;
  flex-direction: row;
  gap: 0;
}

.mini-half {
  flex: 1;
  height: 100%;
  padding: 6px 3px 6px 6px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  overflow: hidden;
}

.mini-half-light {
  background: #f4f6fa;
}

.mini-half-dark {
  background: #12151e;
  padding: 6px 6px 6px 3px;
}

.mini-bar {
  height: 6px;
  width: 48%;
  border-radius: 999px;
  background: rgba(113, 113, 122, 0.28);
}

.mini-card {
  height: 14px;
  width: 100%;
  border-radius: 4px;
  background: #ffffff;
  border: 1px solid rgba(24, 24, 27, 0.06);
}

.mini-card.short {
  height: 10px;
  width: 72%;
}

.mode-dark .mini-card,
.mini-half-dark .mini-card {
  background: #1e222e;
  border-color: rgba(255, 255, 255, 0.08);
}

.mode-oled .mini-card {
  background: #101219;
  border-color: rgba(255, 255, 255, 0.1);
}

.mini-dock {
  margin-top: auto;
  height: 10px;
  width: 78%;
  align-self: center;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.72);
  border: 1px solid rgba(24, 24, 27, 0.1);
  position: relative;
}

.mini-dock::after {
  content: '';
  position: absolute;
  left: 3px;
  top: 2px;
  bottom: 2px;
  width: 28%;
  border-radius: 999px;
  background: var(--m-accent, #3b556e);
  opacity: 0.78;
}

.mode-dark .mini-dock,
.mode-oled .mini-dock,
.mini-half-dark .mini-dock {
  background: rgba(34, 39, 52, 0.75);
  border-color: rgba(255, 255, 255, 0.14);
}

.mini-dock.docked {
  width: calc(100% + 12px);
  margin: auto -6px -6px;
  border-radius: 0;
  height: 12px;
  border-left: none;
  border-right: none;
  border-bottom: none;
}

/* Mini frosted glass demo card */
.mini-glass-demo {
  background: #eef1f7;
  padding: 0;
  justify-content: center;
  align-items: center;
}

.mini-glass-demo.dark {
  background: #10131c;
}

.demo-orb {
  position: absolute;
  border-radius: 50%;
}

.demo-orb.orb-a {
  width: 34px;
  height: 34px;
  top: 6px;
  left: 12px;
  opacity: 0.85;
}

.demo-orb.orb-b {
  width: 32px;
  height: 32px;
  bottom: 4px;
  right: 12px;
  background: #4e8a78;
  opacity: 0.82;
}

.demo-frost-pane {
  position: relative;
  z-index: 1;
  width: 72%;
  height: 34px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.5);
}

.mini-glass-demo.glass-none .demo-frost-pane {
  background: #ffffff;
  border-color: rgba(24, 24, 27, 0.12);
}

.mini-glass-demo.dark.glass-none .demo-frost-pane {
  background: #1a1e29;
  border-color: rgba(255, 255, 255, 0.12);
}

.mini-glass-demo.glass-standard .demo-frost-pane {
  background: rgba(255, 255, 255, 0.44);
  backdrop-filter: blur(8px) saturate(160%);
  -webkit-backdrop-filter: blur(8px) saturate(160%);
}

.mini-glass-demo.dark.glass-standard .demo-frost-pane {
  background: rgba(24, 28, 38, 0.46);
  border-color: rgba(255, 255, 255, 0.18);
}

.mini-glass-demo.glass-ultra .demo-frost-pane {
  background: rgba(255, 255, 255, 0.24);
  backdrop-filter: blur(11px) saturate(185%);
  -webkit-backdrop-filter: blur(11px) saturate(185%);
}

.mini-glass-demo.dark.glass-ultra .demo-frost-pane {
  background: rgba(18, 22, 32, 0.26);
  border-color: rgba(255, 255, 255, 0.22);
}

/* Swatches row */
.swatch-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.swatch-item {
  position: relative;
  padding: 6px 10px 6px 7px;
  border-radius: 999px;
  border: 1.5px solid var(--nfr-border);
  background: var(--nfr-subtle);
  color: var(--nfr-text);
  font-family: inherit;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition:
    border-color 180ms var(--nfr-ease-out),
    background-color 180ms var(--nfr-ease-out),
    transform 240ms var(--nfr-ease-spring);
}

.swatch-item:hover {
  border-color: var(--nfr-primary);
}

.swatch-item:active {
  transform: scale(0.94);
  transition-duration: 85ms;
}

.swatch-item.active {
  border-color: var(--nfr-primary);
  background: var(--nfr-primary-soft);
}

.swatch-ball {
  width: 24px;
  height: 24px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  border: 1px solid rgba(128, 128, 140, 0.22);
  transition: transform 280ms var(--nfr-ease-spring);
}

.swatch-item.active .swatch-ball {
  transform: scale(1.08);
}

.custom-ball {
  background: conic-gradient(from 0deg, #b85c4a, #b58d4c, #4b8271, #4a6b8a, #636b96, #b85c4a);
  color: #ffffff;
}

.swatch-check {
  animation: swatch-pop 260ms cubic-bezier(0.34, 1.56, 0.64, 1);
}

@keyframes swatch-pop {
  from {
    opacity: 0;
    transform: scale(0.4);
  }
  to {
    opacity: 1;
    transform: scale(1);
  }
}

.swatch-name {
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
}

.hidden-color-input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}

@media (max-width: 640px) {
  .ts-two-col-groups {
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
  }

  .ts-grid-3 {
    gap: 8px;
  }

  .ts-choice {
    padding: 8px 6px 7px;
  }

  .mini-screen {
    height: 54px;
  }
}
</style>
