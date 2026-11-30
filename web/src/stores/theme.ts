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
  canvas?: string
  subtle?: string
  inset?: string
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
    key: 'slate',
    label: '雾海灰蓝',
    light: {
      color: '#3B556E',
      hover: '#4A6782',
      pressed: '#2E4459',
      onPrimary: '#FFFFFF',
      soft: 'rgba(59, 85, 110, 0.10)',
      canvas: '#F4F6F9',
      subtle: '#ECEFF4',
      inset: '#E2E7EE',
    },
    dark: {
      color: '#8BA7C2',
      hover: '#A3BCD4',
      pressed: '#7291AF',
      onPrimary: '#0B1219',
      soft: 'rgba(139, 167, 194, 0.16)',
      canvas: '#090B0F',
      subtle: '#1C2029',
      inset: '#252A36',
    },
  },
  {
    key: 'pine',
    label: '松针青墨',
    light: {
      color: '#2F5D50',
      hover: '#3B7061',
      pressed: '#244A3F',
      onPrimary: '#FFFFFF',
      soft: 'rgba(47, 93, 80, 0.10)',
      canvas: '#F4F7F6',
      subtle: '#EBF0EE',
      inset: '#E1E8E5',
    },
    dark: {
      color: '#7FB0A1',
      hover: '#98C4B6',
      pressed: '#689A8B',
      onPrimary: '#091612',
      soft: 'rgba(127, 176, 161, 0.16)',
      canvas: '#090C0B',
      subtle: '#1B2220',
      inset: '#242D2A',
    },
  },
  {
    key: 'terracotta',
    label: '陶土赤褐',
    light: {
      color: '#944A39',
      hover: '#A85845',
      pressed: '#7A3B2D',
      onPrimary: '#FFFFFF',
      soft: 'rgba(148, 74, 57, 0.10)',
      canvas: '#F8F5F4',
      subtle: '#F1ECEA',
      inset: '#E8E1DE',
    },
    dark: {
      color: '#CF8C7B',
      hover: '#DEA495',
      pressed: '#BC7665',
      onPrimary: '#1C0E0A',
      soft: 'rgba(207, 140, 123, 0.16)',
      canvas: '#0D0A0A',
      subtle: '#231D1C',
      inset: '#2D2524',
    },
  },
  {
    key: 'indigo',
    label: '靛墨青灰',
    light: {
      color: '#424B6E',
      hover: '#515C85',
      pressed: '#343C59',
      onPrimary: '#FFFFFF',
      soft: 'rgba(66, 75, 110, 0.10)',
      canvas: '#F5F5F9',
      subtle: '#ECEEF4',
      inset: '#E3E5EE',
    },
    dark: {
      color: '#959EC4',
      hover: '#ACB4D6',
      pressed: '#7E88B0',
      onPrimary: '#0D0F1A',
      soft: 'rgba(149, 158, 196, 0.16)',
      canvas: '#0A0B0F',
      subtle: '#1D1F29',
      inset: '#262936',
    },
  },
  {
    key: 'ochre',
    label: '麦芽暖铜',
    light: {
      color: '#8A6836',
      hover: '#9E7942',
      pressed: '#70542A',
      onPrimary: '#FFFFFF',
      soft: 'rgba(138, 104, 54, 0.11)',
      canvas: '#F8F6F2',
      subtle: '#F1EDE6',
      inset: '#E7E2D9',
    },
    dark: {
      color: '#C9AA74',
      hover: '#D9BE8F',
      pressed: '#B5955E',
      onPrimary: '#191206',
      soft: 'rgba(201, 170, 116, 0.16)',
      canvas: '#0C0B09',
      subtle: '#221F1A',
      inset: '#2C2822',
    },
  },
]

const LEGACY_PRIMARY_MAP: Record<string, string> = {
  cobalt: 'slate',
  ocean: 'slate',
  emerald: 'pine',
  violet: 'indigo',
  amber: 'ochre',
}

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
  if (saved && LEGACY_PRIMARY_MAP[saved]) {
    const migrated = LEGACY_PRIMARY_MAP[saved]
    safeSet(PRIMARY_KEY, migrated)
    return migrated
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
  const customColor = ref(normalizeHex(safeGet(CUSTOM_COLOR_KEY) || '') || '#3B556E')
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
        bodyColor: dark
          ? oled
            ? '#000000'
            : tone.canvas || '#090A0E'
          : tone.canvas || '#F5F6F9',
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
    const oled = isDark.value && pureBlack.value
    root.classList.toggle('dark', isDark.value)
    root.classList.toggle('pure-black', oled)
    root.dataset.glass = glassMode.value
    root.style.setProperty('--nfr-primary', tone.color)
    root.style.setProperty('--nfr-on-primary', tone.onPrimary)
    root.style.setProperty('--nfr-primary-soft', tone.soft)

    // Apply subtle mineral tonal canvas tinting for non-graphite presets (skipped in OLED pure black)
    if (!oled && tone.canvas) {
      root.style.setProperty('--nfr-canvas', tone.canvas)
    } else {
      root.style.removeProperty('--nfr-canvas')
    }
    if (!oled && tone.subtle) {
      root.style.setProperty('--nfr-subtle', tone.subtle)
    } else {
      root.style.removeProperty('--nfr-subtle')
    }
    if (!oled && tone.inset) {
      root.style.setProperty('--nfr-inset', tone.inset)
    } else {
      root.style.removeProperty('--nfr-inset')
    }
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
