import type { PortConflict } from '@/types/api'

export class APIError extends Error {
  status: number
  code?: string
  retryAfterSeconds?: number
  conflicts?: PortConflict[]
  suggestedStart?: number
  suggestedEnd?: number

  constructor(
    status: number,
    message: string,
    retryAfterSeconds?: number,
    extra?: {
      code?: string
      conflicts?: PortConflict[]
      suggestedStart?: number
      suggestedEnd?: number
    }
  ) {
    super(message)
    this.status = status
    this.retryAfterSeconds = retryAfterSeconds
    this.code = extra?.code
    this.conflicts = extra?.conflicts
    this.suggestedStart = extra?.suggestedStart
    this.suggestedEnd = extra?.suggestedEnd
  }
}

let csrfToken = ''
let unauthorizedHandler: (() => void) | null = null

export function setCSRFToken(token: string) {
  csrfToken = token
}

export function setUnauthorizedHandler(fn: () => void) {
  unauthorizedHandler = fn
}

export async function apiRequest<T>(
  path: string,
  options: {
    method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
    body?: unknown
    skipAuthRedirect?: boolean
  } = {}
): Promise<T> {
  const method = options.method ?? 'GET'
  const headers: Record<string, string> = {
    Accept: 'application/json',
  }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (method !== 'GET' && csrfToken) {
    headers['X-CSRF'] = csrfToken
  }

  const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null
  const timer = ctrl ? setTimeout(() => ctrl.abort(), 15000) : null
  let res: Response
  try {
    res = await fetch(`/nfr/api${path}`, {
      method,
      headers,
      credentials: 'same-origin',
      cache: 'no-store',
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
      signal: ctrl ? ctrl.signal : undefined,
    })
  } catch (err) {
    if (err instanceof Error && err.name === 'AbortError') {
      throw new APIError(0, '请求超时，请检查网络后重试')
    }
    throw err
  } finally {
    if (timer) clearTimeout(timer)
  }

  const text = await res.text()
  let data: Record<string, unknown> = {}
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }

  if (!res.ok) {
    if (res.status === 401 && !options.skipAuthRedirect && unauthorizedHandler) {
      unauthorizedHandler()
    }
    const msg =
      (typeof data.error === 'string' && data.error) ||
      (typeof data.message === 'string' && data.message) ||
      `请求失败 (${res.status})`
    const retry = typeof data.retry_after_seconds === 'number' ? data.retry_after_seconds : undefined
    const code = typeof data.code === 'string' ? data.code : undefined
    const conflicts = Array.isArray(data.conflicts)
      ? (data.conflicts as PortConflict[]).filter(
          (c) => c && typeof c.port === 'number' && typeof c.reason === 'string'
        )
      : undefined
    const suggestedStart = typeof data.suggested_start === 'number' ? data.suggested_start : undefined
    const suggestedEnd = typeof data.suggested_end === 'number' ? data.suggested_end : undefined
    throw new APIError(res.status, msg, retry, {
      code,
      conflicts: conflicts && conflicts.length > 0 ? conflicts : undefined,
      suggestedStart,
      suggestedEnd,
    })
  }

  return data as T
}

export async function apiUpload<T>(path: string, blob: Blob): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': blob.type || 'application/octet-stream',
  }
  if (csrfToken) {
    headers['X-CSRF'] = csrfToken
  }
  const res = await fetch(`/nfr/api${path}`, {
    method: 'POST',
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
    body: blob,
  })
  const text = await res.text()
  let data: Record<string, unknown> = {}
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = { error: text }
    }
  }
  if (!res.ok) {
    if (res.status === 401 && unauthorizedHandler) {
      unauthorizedHandler()
    }
    const msg = typeof data.error === 'string' && data.error ? data.error : `上传失败 (${res.status})`
    throw new APIError(res.status, msg)
  }
  return data as T
}
