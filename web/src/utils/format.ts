import type { Tunnel } from '@/types/api'

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let idx = 0
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  const digits = v >= 100 || idx === 0 ? 0 : 1
  return `${v.toFixed(digits)} ${units[idx]}`
}

export function formatRate(bytesPerSec: number): string {
  return `${formatBytes(bytesPerSec)}/s`
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return '从未'
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return iso
  const diffSec = Math.max(0, Math.floor((Date.now() - t) / 1000))
  if (diffSec < 10) return '刚刚'
  if (diffSec < 60) return `${diffSec} 秒前`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}

export function formatClock(ts: number | string): string {
  const d = typeof ts === 'number' ? new Date(ts * 1000) : new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

export const MAX_PORT_RANGE_SPAN = 100

export function isPortRangeTunnel(t: Pick<Tunnel, 'remote_port' | 'remote_port_end'>): boolean {
  return Boolean(t.remote_port > 0 && t.remote_port_end && t.remote_port_end > t.remote_port)
}

export function tunnelPortCount(t: Pick<Tunnel, 'remote_port' | 'remote_port_end'>): number {
  if (isPortRangeTunnel(t)) {
    return (t.remote_port_end as number) - t.remote_port + 1
  }
  return t.remote_port > 0 ? 1 : 0
}

export function tunnelPortLabel(t: Pick<Tunnel, 'remote_port' | 'remote_port_end'>): string {
  if (isPortRangeTunnel(t)) {
    return `${t.remote_port}-${t.remote_port_end}`
  }
  return t.remote_port > 0 ? String(t.remote_port) : ''
}

export function tunnelLocalDisplay(t: Pick<Tunnel, 'local' | 'remote_port' | 'remote_port_end'>): string {
  if (!isPortRangeTunnel(t)) return t.local
  const span = (t.remote_port_end as number) - t.remote_port
  const raw = (t.local || '').trim()
  const v6 = raw.match(/^\[([^\]]+)\]:(\d+)$/)
  if (v6) {
    const start = Number(v6[2])
    if (Number.isFinite(start) && start > 0) {
      return `[${v6[1]}]:${start}-${start + span}`
    }
    return t.local
  }
  const idx = raw.lastIndexOf(':')
  if (idx > 0) {
    const start = Number(raw.slice(idx + 1))
    if (Number.isFinite(start) && start > 0) {
      return `${raw.slice(0, idx)}:${start}-${start + span}`
    }
  }
  return t.local
}

export function parsePortRangeText(raw: string): {
  start: number
  end: number
  count: number
  error?: string
} {
  const s = (raw || '').trim()
  if (!s) return { start: 0, end: 0, count: 0, error: '请填写端口范围，例如 2333-2360' }
  const m = s.match(/^(\d+)\s*[-~～—:]\s*(\d+)$/)
  if (!m) {
    return { start: 0, end: 0, count: 0, error: '格式应为「起始端口-结束端口」，例如 2333-2360' }
  }
  const start = Number(m[1])
  const end = Number(m[2])
  if (!Number.isInteger(start) || !Number.isInteger(end) || start < 1 || start > 65535 || end < 1 || end > 65535) {
    return { start: 0, end: 0, count: 0, error: '端口必须在 1–65535 之间' }
  }
  if (end <= start) {
    return { start, end, count: 0, error: '结束端口必须大于起始端口（单端口请使用「普通单端口穿透」）' }
  }
  const count = end - start + 1
  if (count > MAX_PORT_RANGE_SPAN) {
    return {
      start,
      end,
      count,
      error: `单条隧道最多支持 ${MAX_PORT_RANGE_SPAN} 个连续端口（当前共 ${count} 个，例如 ${start}-${start + MAX_PORT_RANGE_SPAN - 1}）`,
    }
  }
  return { start, end, count }
}

export function tunnelPublicAddress(t: Tunnel): string {
  if (t.type === 'http') {
    if (t.hosts && t.hosts.length > 0) {
      return `http://${t.hosts[0]}`
    }
    if (t.public_host && t.remote_port > 0) {
      return `http://${t.public_host}:${t.remote_port}`
    }
    if (t.remote_port > 0) {
      return `:${t.remote_port}`
    }
    return '待配置域名或端口'
  }
  const portLabel = tunnelPortLabel(t)
  if (t.public_host && portLabel) {
    return `${t.public_host}:${portLabel}`
  }
  if (portLabel) {
    return `:${portLabel}`
  }
  return '未分配端口'
}

export function tunnelHttpHref(t: Tunnel): string | null {
  if (t.type !== 'http') return null
  if (t.hosts && t.hosts.length > 0) return `http://${t.hosts[0]}`
  if (t.public_host && t.remote_port > 0) return `http://${t.public_host}:${t.remote_port}`
  return null
}

export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false

  // Synchronous fallback helper so plain-HTTP mobile browsers preserve user gesture
  // and mount inside active modal/drawer containers to avoid Naive UI focus-trap stealing focus.
  const execFallback = (): boolean => {
    try {
      const activeEl = document.activeElement as HTMLElement | null
      const container =
        (activeEl?.closest?.('.n-modal, .n-drawer, [role="dialog"]') as HTMLElement | null) ||
        (document.querySelector('.n-modal, .n-drawer') as HTMLElement | null) ||
        document.body

      const el = document.createElement('textarea')
      el.value = text
      el.setAttribute('inputmode', 'none')
      el.setAttribute('aria-hidden', 'true')
      el.style.position = 'fixed'
      el.style.top = '0'
      el.style.left = '0'
      el.style.width = '2em'
      el.style.height = '2em'
      el.style.padding = '0'
      el.style.border = 'none'
      el.style.outline = 'none'
      el.style.boxShadow = 'none'
      el.style.background = 'transparent'
      el.style.opacity = '0.01'
      el.style.fontSize = '16px'
      el.style.zIndex = '99999'

      container.appendChild(el)
      el.focus({ preventScroll: true })
      el.select()
      el.setSelectionRange(0, text.length)

      const ok = document.execCommand('copy')
      container.removeChild(el)
      activeEl?.focus?.({ preventScroll: true })
      return ok
    } catch {
      return false
    }
  }

  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function' && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      return execFallback()
    }
  }

  return execFallback()
}

export function downloadTextFile(filename: string, content: string) {
  const blob = new Blob([content], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}
