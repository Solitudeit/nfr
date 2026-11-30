import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { darkTheme, type GlobalThemeOverrides } from 'naive-ui'

export type ThemeMode = 'system' | 'light' | 'dark'
export type GlassMode = 'none' | 'standard' | 'ultra'
export type PageTransitionMode = 'slide' | 'fade'

export interface PrimaryTone {
  color: string
  hover: string
  pressed: string
  onPrimary: string
  soft: string
}

export interface PrimaryPreset {
  key: string
  label: string
  light: PrimaryTone
  dark: PrimaryTone
}

export const PRIMARY_PRESETS: PrimaryPreset[] = [
  {
    key: 'graphite',
    label: '极简石墨',
    light: {
      color: '#18181B',
      hover: '#27272A',
      pressed: '#09090B',
      onPrimary: '#FFFFFF',
      soft: 'rgba(24, 24, 27, 0.08)',
    },
    dark: {
      color: '#F4F4F5',
      hover: '#FFFFFF',
      pressed: '#D4D4D8',
      onPrimary: '#09090B',
      soft: 'rgba(244, 244, 245, 0.12)',
    },
  },
  {
    key: 'cobalt',
    label: '云蓝石板',
    light: {
      color: '#2563EB',
      hover: '#3B82F6',
      pressed: '#1D4ED8',
      onPrimary: '#FFFFFF',
      soft: 'rgba(37, 99, 235, 0.1)',
    },
    dark: {
      color: '#3B82F6',
      hover: '#60A5FA',
      pressed: '#2563EB',
      onPrimary: '#FFFFFF',
      soft: 'rgba(59, 130, 246, 0.16)',
    },
  },
  {
    key: 'ocean',
    label: '冰蓝青',
    light: {
      color: '#0284C7',
      hover: '#0EA5E9',
      pressed: '#0369A1',
      onPrimary: '#FFFFFF',
      soft: 'rgba(2, 132, 199, 0.1)',
    },
    dark: {
      color: '#38BDF8',
      hover: '#7DD3FC',
      pressed: '#0EA5E9',
      onPrimary: '#09090B',
      soft: 'rgba(56, 189, 248, 0.16)',
    },
  },
  {
    key: 'emerald',
    label: '翠玉青',
    light: {
      color: '#059669',
      hover: '#10B981',
      pressed: '#047857',
      onPrimary: '#FFFFFF',
      soft: 'rgba(5, 150, 105, 0.1)',
    },
    dark: {
      color: '#34D399',
      hover: '#6EE7B7',
      pressed: '#10B981',
      onPrimary: '#052E16',
      soft: 'rgba(52, 211, 153, 0.16)',
    },
  },
  {
    key: 'violet',
    label: '暮光紫',
    light: {
      color: '#7C3AED',
      hover: '#8B5CF6',
      pressed: '#6D28D9',
      onPrimary: '#FFFFFF',
      soft: 'rgba(124, 58, 237, 0.1)',
    },
    dark: {
      color: '#A78BFA',
      hover: '#C4B5FD',
      pressed: '#8B5CF6',
      onPrimary: '#1E1B4B',
      soft: 'rgba(167, 139, 250, 0.16)',
    },
  },
  {
    key: 'amber',
    label: '琥珀橙',
    light: {
      color: '#D97706',
      hover: '#F59E0B',
      pressed: '#B45309',
      onPrimary: '#FFFFFF',
      soft: 'rgba(217, 119, 6, 0.11)',
    },
    dark: {
      color: '#FBBF24',
      hover: '#FCD34D',
      pressed: '#F59E0B',
      onPrimary: '#291700',
      soft: 'rgba(251, 191, 36, 0.16)',
    },
  },
]

const DARK_KEY = 'nfr_theme_dark'
const MODE_KEY = 'nfr_theme_mode'
const PURE_BLACK_KEY = 'nfr_theme_pure_black'
const PRIMARY_KEY = 'nfr_theme_primary'
const CUSTOM_COLOR_KEY = 'nfr_theme_custom_color'
const GLASS_KEY = 'nfr_theme_glass'
const DOCK_KEY = 'nfr_theme_floating_dock'
const TRANSITION_KEY = 'nfr_theme_page_transition'

function safeGet(key: string): string | null {
  try {
    return window.localStorage.getItem(key)
  } catch {
    return null
  }
}

function safeSet(key: string, val: string): void {
  try {
    window.localStorage.setItem(key, val)
  } catch {
    // Ignore restricted mobile WebView storage errors
  }
}

function normalizeHex(raw: string): string {
  const m = raw.trim().match(/^#?([0-9a-fA-F]{6})$/)
  return m ? `#${m[1].toUpperCase()}` : ''
}

function parseHex(hex: string): [number, number, number] {
  const clean = hex.replace('#', '')
  return [
    parseInt(clean.slice(0, 2), 16),
    parseInt(clean.slice(2, 4), 16),
    parseInt(clean.slice(4, 6), 16),
  ]
}

function shadeHex(hex: string, delta: number): string {
  const [r, g, b] = parseHex(hex)
  const shift = (c: number) => Math.max(0, Math.min(255, Math.round(c + delta)))
  return `#${[shift(r), shift(g), shift(b)]
    .map((v) => v.toString(16).padStart(2, '0'))
    .join('')
    .toUpperCase()}`
}

function buildCustomTone(hex: string, dark: boolean): PrimaryTone {
  const [r, g, b] = parseHex(hex)
  const luminance = (0.299 * r + 0.587 * g + 0.114 * b) / 255
  return {
    color: hex,
    hover: shadeHex(hex, dark ? 22 : 16),
    pressed: shadeHex(hex, dark ? -18 : -22),
    onPrimary: luminance > 0.62 ? '#09090B' : '#FFFFFF',
    soft: `rgba(${r}, ${g}, ${b}, ${dark ? 0.17 : 0.11})`,
  }
}

function resolveInitialMode(): ThemeMode {
  const saved = safeGet(MODE_KEY)
  if (saved === 'system' || saved === 'light' || saved === 'dark') {
    return saved
  }
  // Backward compatibility with legacy nfr_theme_dark flag; default remains light.
  return safeGet(DARK_KEY) === '1' ? 'dark' : 'light'
}

function resolveInitialPrimary(): string {
  const saved = safeGet(PRIMARY_KEY)
  if (saved === 'custom' && normalizeHex(safeGet(CUSTOM_COLOR_KEY) || '')) {
    return 'custom'
  }
  if (saved && PRIMARY_PRESETS.some((p) => p.key === saved)) {
    return saved
  }
  safeSet(PRIMARY_KEY, 'graphite')
  return 'graphite'
}

function resolveInitialGlass(): GlassMode {
  const saved = safeGet(GLASS_KEY)
  if (saved === 'none' || saved === 'standard' || saved === 'ultra') {
    return saved
  }
  return 'standard'
}

function resolveInitialDock(): boolean {
  const saved = safeGet(DOCK_KEY)
  if (saved === '0') return false
  return true
}

function resolveInitialTransition(): PageTransitionMode {
  return safeGet(TRANSITION_KEY) === 'fade' ? 'fade' : 'slide'
}

export const useThemeStore = defineStore('theme', () => {
  const mediaQuery =
    typeof window !== 'undefined' && window.matchMedia
      ? window.matchMedia('(prefers-color-scheme: dark)')
      : null
  const systemDark = ref(Boolean(mediaQuery?.matches))
  if (mediaQuery) {
    const onChange = (ev: MediaQueryListEvent) => {
      systemDark.value = ev.matches
    }
    mediaQuery.addEventListener?.('change', onChange)
  }

  const themeMode = ref<ThemeMode>(resolveInitialMode())
  const pureBlack = ref(safeGet(PURE_BLACK_KEY) === '1')
  const primaryKey = ref(resolveInitialPrimary())
  const customColor = ref(normalizeHex(safeGet(CUSTOM_COLOR_KEY) || '') || '#0EA5E9')
  const glassMode = ref<GlassMode>(resolveInitialGlass())
  const floatingDock = ref<boolean>(resolveInitialDock())
  const pageTransition = ref<PageTransitionMode>(resolveInitialTransition())

  const isDark = computed(() => {
    if (themeMode.value === 'system') return systemDark.value
    return themeMode.value === 'dark'
  })

  const activePreset = computed(
    () => PRIMARY_PRESETS.find((p) => p.key === primaryKey.value) ?? PRIMARY_PRESETS[0]
  )

  const activeTone = computed<PrimaryTone>(() => {
    if (primaryKey.value === 'custom') {
      return buildCustomTone(customColor.value, isDark.value)
    }
    return isDark.value ? activePreset.value.dark : activePreset.value.light
  })

  const naiveTheme = computed(() => (isDark.value ? darkTheme : null))

  const themeOverrides = computed<GlobalThemeOverrides>(() => {
    const tone = activeTone.value
    const dark = isDark.value
    const oled = dark && pureBlack.value
    const glass = glassMode.value
    const switchRailActive = dark
      ? primaryKey.value === 'graphite'
        ? '#52525B'
        : primaryKey.value === 'ocean'
          ? '#0284C7'
          : tone.color
      : tone.color

    const modalSurface =
      glass === 'none'
        ? dark
          ? oled
            ? '#0E1015'
            : '#14161C'
          : '#FFFFFF'
        : glass === 'ultra'
          ? dark
            ? 'rgba(20, 24, 34, 0.24)'
            : 'rgba(255, 255, 255, 0.22)'
          : dark
            ? 'rgba(22, 26, 36, 0.36)'
            : 'rgba(255, 255, 255, 0.34)'

    const popoverSurface =
      glass === 'none'
        ? modalSurface
        : glass === 'ultra'
          ? dark
            ? 'rgba(20, 24, 35, 0.18)'
            : 'rgba(255, 255, 255, 0.18)'
          : dark
            ? 'rgba(22, 26, 36, 0.30)'
            : 'rgba(255, 255, 255, 0.28)'

    return {
      common: {
        primaryColor: tone.color,
        primaryColorHover: tone.hover,
        primaryColorPressed: tone.pressed,
        primaryColorSuppl: tone.hover,
        borderRadius: '8px',
        borderRadiusSmall: '6px',
        fontFamily: "'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Segoe UI', sans-serif",
        fontFamilyMono: "ui-monospace, 'SFMono-Regular', 'Cascadia Code', Menlo, Consolas, monospace",
        bodyColor: dark ? (oled ? '#000000' : '#090A0E') : '#F6F7F9',
        cardColor: dark ? (oled ? '#0D0F14' : '#14161C') : '#FFFFFF',
        modalColor: modalSurface,
        popoverColor: popoverSurface,
        tableColor: dark ? (oled ? '#0D0F14' : '#14161C') : '#FFFFFF',
        inputColor: dark ? (oled ? '#11141B' : '#181B23') : '#FFFFFF',
        borderColor: dark ? 'rgba(255, 255, 255, 0.09)' : 'rgba(24, 24, 27, 0.09)',
        dividerColor: dark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(24, 24, 27, 0.08)',
        textColorBase: dark ? '#FAFAFA' : '#18181B',
        textColor1: dark ? '#FAFAFA' : '#18181B',
        textColor2: dark ? '#A1A1AA' : '#52525B',
        textColor3: dark ? '#71717A' : '#71717A',
      },
      Button: {
        textColorPrimary: tone.onPrimary,
        textColorHoverPrimary: tone.onPrimary,
        textColorPressedPrimary: tone.onPrimary,
        textColorFocusPrimary: tone.onPrimary,
        textColorDisabledPrimary: tone.onPrimary,
      },
      Switch: {
        railColorActive: switchRailActive,
        buttonColor: '#FFFFFF',
      },
      Checkbox: {
        checkMarkColor: tone.onPrimary,
      },
      Radio: {
        buttonTextColorActive: tone.color,
        buttonColorActive: tone.soft,
        buttonBorderColorActive: tone.color,
      },
      Menu: {
        itemColorActive: tone.soft,
        itemColorActiveHover: tone.soft,
        itemTextColorActive: tone.color,
        itemTextColorActiveHover: tone.color,
        itemIconColorActive: tone.color,
        itemIconColorActiveHover: tone.color,
      },
      Card: {
        borderRadius: '14px',
      },
      Modal: {
        borderRadius: '18px',
      },
      Drawer: {
        borderRadius: '18px',
      },
      Dialog: {
        borderRadius: '18px',
      },
      Dropdown: {
        borderRadius: '14px',
      },
    }
  })

  function syncDOM() {
    if (typeof document === 'undefined') return
    const root = document.documentElement
    const tone = activeTone.value
    root.classList.toggle('dark', isDark.value)
    root.classList.toggle('pure-black', isDark.value && pureBlack.value)
    root.dataset.glass = glassMode.value
    root.style.setProperty('--nfr-primary', tone.color)
    root.style.setProperty('--nfr-on-primary', tone.onPrimary)
    root.style.setProperty('--nfr-primary-soft', tone.soft)
  }

  function setThemeMode(mode: ThemeMode) {
    themeMode.value = mode
    safeSet(MODE_KEY, mode)
    safeSet(DARK_KEY, (mode === 'dark' || (mode === 'system' && systemDark.value)) ? '1' : '0')
  }

  function setDark(val: boolean) {
    setThemeMode(val ? 'dark' : 'light')
  }

  function toggleDark() {
    setDark(!isDark.value)
  }

  function setPureBlack(val: boolean) {
    pureBlack.value = val
    safeSet(PURE_BLACK_KEY, val ? '1' : '0')
  }

  function setPrimary(key: string) {
    if (key === 'custom') {
      primaryKey.value = 'custom'
      safeSet(PRIMARY_KEY, 'custom')
      return
    }
    if (!PRIMARY_PRESETS.some((p) => p.key === key)) return
    primaryKey.value = key
    safeSet(PRIMARY_KEY, key)
  }

  function setCustomColor(hex: string) {
    const clean = normalizeHex(hex)
    if (!clean) return
    customColor.value = clean
    safeSet(CUSTOM_COLOR_KEY, clean)
    primaryKey.value = 'custom'
    safeSet(PRIMARY_KEY, 'custom')
  }

  function setGlassMode(mode: GlassMode) {
    glassMode.value = mode
    safeSet(GLASS_KEY, mode)
  }

  function setFloatingDock(val: boolean) {
    floatingDock.value = val
    safeSet(DOCK_KEY, val ? '1' : '0')
  }

  function setPageTransition(mode: PageTransitionMode) {
    pageTransition.value = mode
    safeSet(TRANSITION_KEY, mode)
  }

  watch([isDark, pureBlack, activeTone, glassMode], syncDOM, { immediate: true })

  return {
    themeMode,
    isDark,
    pureBlack,
    primaryKey,
    customColor,
    glassMode,
    floatingDock,
    pageTransition,
    activePreset,
    activeTone,
    naiveTheme,
    themeOverrides,
    setThemeMode,
    setDark,
    toggleDark,
    setPureBlack,
    setPrimary,
    setCustomColor,
    setGlassMode,
    setFloatingDock,
    setPageTransition,
  }
})
