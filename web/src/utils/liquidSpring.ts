/**
 * Exact 1:1 analytical port of FlClash / prism_ui spring physics, riseAndFall,
 * and smooth-min SDF metaball ("goo") silhouette extraction for CSS clip-path.
 * Optimized for 60/120fps: reusable typed grid buffer, coarser smooth quadratic
 * spline extraction (~45 segments instead of ~140), zero React/Vue overhead.
 */

export interface SpringSpec {
  mass: number
  stiffness: number
  dampingRatio: number
}

export interface SpringEvaluator {
  x(timeSeconds: number): number
}

export interface BoxRect {
  left: number
  top: number
  width: number
  height: number
}

// Reusable scratch buffer to avoid per-frame Float32Array GC churn
let scratchGrid = new Float32Array(2500)

/**
 * Exact analytical solution of a damped harmonic oscillator (matches Flutter's
 * SpringSimulation with initial velocity 0).
 */
export function createSpring(
  spec: SpringSpec,
  start: number,
  end: number,
  initialVelocity = 0
): SpringEvaluator {
  const { mass, stiffness, dampingRatio } = spec
  const w0 = Math.sqrt(stiffness / mass)
  const x0 = start - end
  const v0 = initialVelocity

  if (dampingRatio < 1) {
    const wd = w0 * Math.sqrt(1 - dampingRatio * dampingRatio)
    const decay = dampingRatio * w0
    const A = x0
    const B = (v0 + decay * x0) / wd
    return {
      x(t: number): number {
        if (t <= 0) return start
        const env = Math.exp(-decay * t)
        return end + env * (A * Math.cos(wd * t) + B * Math.sin(wd * t))
      },
    }
  }

  if (Math.abs(dampingRatio - 1) < 1e-6) {
    const A = x0
    const B = v0 + w0 * x0
    return {
      x(t: number): number {
        if (t <= 0) return start
        return end + (A + B * t) * Math.exp(-w0 * t)
      },
    }
  }

  const s = Math.sqrt(dampingRatio * dampingRatio - 1)
  const r1 = -w0 * (dampingRatio - s)
  const r2 = -w0 * (dampingRatio + s)
  const c2 = (v0 - r1 * x0) / (r2 - r1)
  const c1 = x0 - c2
  return {
    x(t: number): number {
      if (t <= 0) return start
      return end + c1 * Math.exp(r1 * t) + c2 * Math.exp(r2 * t)
    },
  }
}

/**
 * Exact prism_ui motion.dart riseAndFall: peaks at 1.0 when time === peak,
 * smoothly rising from 0 and decaying back to 0.
 */
export function riseAndFall(time: number, peak: number, sharpness: number): number {
  if (time <= 0 || peak <= 0) return 0
  const x = time / peak
  return Math.pow(x, sharpness) * Math.exp(sharpness * (1 - x))
}

export function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t
}

export function clamp(val: number, min: number, max: number): number {
  return val < min ? min : val > max ? max : val
}

export function rectCenter(r: BoxRect): { x: number; y: number } {
  return { x: r.left + r.width * 0.5, y: r.top + r.height * 0.5 }
}

export function rectFromCenter(cx: number, cy: number, width: number, height: number): BoxRect {
  return {
    left: cx - width * 0.5,
    top: cy - height * 0.5,
    width,
    height,
  }
}

/** Signed distance to a rounded rectangle (negative inside, positive outside). */
export function roundedRectSDF(r: BoxRect, radius: number, px: number, py: number): number {
  const halfW = r.width * 0.5
  const halfH = r.height * 0.5
  const round = Math.min(Math.max(0, radius), Math.min(halfW, halfH))
  const qx = Math.abs(px - (r.left + halfW)) - halfW + round
  const qy = Math.abs(py - (r.top + halfH)) - halfH + round
  const outX = qx > 0 ? qx : 0
  const outY = qy > 0 ? qy : 0
  return Math.hypot(outX, outY) + Math.min(qx > qy ? qx : qy, 0) - round
}

/** Polynomial smooth-min (quadratic smin) for liquid metaball fusion. */
export function smoothMin(a: number, b: number, k: number): number {
  if (k <= 0.001) return a < b ? a : b
  const diff = a - b
  const absDiff = diff < 0 ? -diff : diff
  const h = absDiff < k ? (k - absDiff) / k : 0
  return (a < b ? a : b) - h * h * k * 0.25
}

/** Exact prism_ui gooPairDepth: >= 0 when b is completely absorbed inside a. */
export function gooPairDepth(a: BoxRect, radius: number, b: BoxRect, blend: number): number {
  const d0 = roundedRectSDF(a, radius, b.left, b.top)
  const d1 = roundedRectSDF(a, radius, b.left + b.width, b.top)
  const d2 = roundedRectSDF(a, radius, b.left, b.top + b.height)
  const d3 = roundedRectSDF(a, radius, b.left + b.width, b.top + b.height)
  const outermost = Math.max(d0, d1, d2, d3)
  return -outermost - blend
}

/** Rounded rectangle as a crisp 8-command SVG path string. */
export function roundedRectPath(r: BoxRect, radius: number): string {
  const rad = Math.max(0, Math.min(radius, r.width * 0.5, r.height * 0.5))
  const x = r.left
  const y = r.top
  const w = r.width
  const h = r.height
  const f = (n: number) => n.toFixed(1)
  if (rad <= 0.1) {
    return `M ${f(x)} ${f(y)} H ${f(x + w)} V ${f(y + h)} H ${f(x)} Z`
  }
  return (
    `M ${f(x + rad)} ${f(y)} ` +
    `H ${f(x + w - rad)} ` +
    `A ${f(rad)} ${f(rad)} 0 0 1 ${f(x + w)} ${f(y + rad)} ` +
    `V ${f(y + h - rad)} ` +
    `A ${f(rad)} ${f(rad)} 0 0 1 ${f(x + w - rad)} ${f(y + h)} ` +
    `H ${f(x + rad)} ` +
    `A ${f(rad)} ${f(rad)} 0 0 1 ${f(x)} ${f(y + h - rad)} ` +
    `V ${f(y + rad)} ` +
    `A ${f(rad)} ${f(rad)} 0 0 1 ${f(x + rad)} ${f(y)} Z`
  )
}

type EdgePair = [number, number]
const MS_TABLE: EdgePair[][] = [
  [],
  [[3, 2]],
  [[2, 1]],
  [[3, 1]],
  [[1, 0]],
  [
    [3, 0],
    [1, 2],
  ],
  [[2, 0]],
  [[3, 0]],
  [[0, 3]],
  [[0, 2]],
  [
    [0, 1],
    [2, 3],
  ],
  [[0, 1]],
  [[1, 3]],
  [[1, 2]],
  [[2, 3]],
  [],
]

/**
 * Extracts smooth closed SVG path(s) of the zero-isosurface of
 * smoothMin(roundedRectSDF(a, radiusA), roundedRectSDF(b, radiusB), blend)
 * via Marching Squares with quadratic midpoint smoothing.
 *
 * Returns `{ path, isPureRect }` so the caller can fast-path hardware-accelerated
 * rounded-rect rendering the instant the droplet is absorbed.
 */
export function buildLiquidGooPath(
  a: BoxRect,
  radiusA: number,
  b: BoxRect,
  blend: number,
  cellSize = 8
): { path: string; isPureRect: boolean } {
  const radiusB = Math.min(b.width, b.height) * 0.5
  if (blend <= 0.5 || b.width <= 0.5 || b.height <= 0.5) {
    return { path: roundedRectPath(a, radiusA), isPureRect: true }
  }
  if (gooPairDepth(a, radiusA, b, blend) >= 0) {
    return { path: roundedRectPath(a, radiusA), isPureRect: true }
  }
  if (gooPairDepth(b, radiusB, a, blend) >= 0) {
    return { path: roundedRectPath(b, radiusB), isPureRect: false }
  }

  const gapX = Math.max(0, Math.max(a.left - (b.left + b.width), b.left - (a.left + a.width)))
  const gapY = Math.max(0, Math.max(a.top - (b.top + b.height), b.top - (a.top + a.height)))
  if (Math.hypot(gapX, gapY) > blend + 1) {
    return { path: `${roundedRectPath(a, radiusA)} ${roundedRectPath(b, radiusB)}`, isPureRect: false }
  }

  const pad = Math.ceil(blend * 0.45 + cellSize * 1.5)
  const minX = Math.min(a.left, b.left) - pad
  const minY = Math.min(a.top, b.top) - pad
  const maxX = Math.max(a.left + a.width, b.left + b.width) + pad
  const maxY = Math.max(a.top + a.height, b.top + b.height) + pad

  const cols = Math.max(10, Math.min(30, Math.ceil((maxX - minX) / cellSize)))
  const rows = Math.max(10, Math.min(34, Math.ceil((maxY - minY) / cellSize)))
  const dx = (maxX - minX) / cols
  const dy = (maxY - minY) / rows

  const stride = cols + 1
  const needed = (cols + 1) * (rows + 1)
  if (scratchGrid.length < needed) {
    scratchGrid = new Float32Array(needed)
  }
  const grid = scratchGrid

  for (let r = 0; r <= rows; r++) {
    const py = minY + r * dy
    const rowOff = r * stride
    for (let c = 0; c <= cols; c++) {
      const px = minX + c * dx
      const dA = roundedRectSDF(a, radiusA, px, py)
      const dB = roundedRectSDF(b, radiusB, px, py)
      grid[rowOff + c] = smoothMin(dA, dB, blend)
    }
  }

  const nextEdge = new Map<number, number>()
  const edgeX = new Map<number, number>()
  const edgeY = new Map<number, number>()

  const vertOffset = (rows + 1) * (cols + 1) * 2
  const hKey = (r: number, c: number) => r * stride + c
  const vKey = (r: number, c: number) => vertOffset + r * stride + c

  function interpEdge(r: number, c: number, edge: number): number {
    if (edge === 0) {
      const k = hKey(r, c)
      if (!edgeX.has(k)) {
        const v0 = grid[r * stride + c]
        const v1 = grid[r * stride + c + 1]
        const t = v0 === v1 ? 0.5 : clamp(-v0 / (v1 - v0), 0.02, 0.98)
        edgeX.set(k, minX + (c + t) * dx)
        edgeY.set(k, minY + r * dy)
      }
      return k
    }
    if (edge === 2) {
      const k = hKey(r + 1, c)
      if (!edgeX.has(k)) {
        const v0 = grid[(r + 1) * stride + c]
        const v1 = grid[(r + 1) * stride + c + 1]
        const t = v0 === v1 ? 0.5 : clamp(-v0 / (v1 - v0), 0.02, 0.98)
        edgeX.set(k, minX + (c + t) * dx)
        edgeY.set(k, minY + (r + 1) * dy)
      }
      return k
    }
    if (edge === 3) {
      const k = vKey(r, c)
      if (!edgeX.has(k)) {
        const v0 = grid[r * stride + c]
        const v1 = grid[(r + 1) * stride + c]
        const t = v0 === v1 ? 0.5 : clamp(-v0 / (v1 - v0), 0.02, 0.98)
        edgeX.set(k, minX + c * dx)
        edgeY.set(k, minY + (r + t) * dy)
      }
      return k
    }
    const k = vKey(r, c + 1)
    if (!edgeX.has(k)) {
      const v0 = grid[r * stride + c + 1]
      const v1 = grid[(r + 1) * stride + c + 1]
      const t = v0 === v1 ? 0.5 : clamp(-v0 / (v1 - v0), 0.02, 0.98)
      edgeX.set(k, minX + (c + 1) * dx)
      edgeY.set(k, minY + (r + t) * dy)
    }
    return k
  }

  for (let r = 0; r < rows; r++) {
    const r0 = r * stride
    const r1 = (r + 1) * stride
    for (let c = 0; c < cols; c++) {
      const mask =
        (grid[r0 + c] < 0 ? 8 : 0) |
        (grid[r0 + c + 1] < 0 ? 4 : 0) |
        (grid[r1 + c + 1] < 0 ? 2 : 0) |
        (grid[r1 + c] < 0 ? 1 : 0)
      if (mask === 0 || mask === 15) continue
      const pairs = MS_TABLE[mask]
      for (let i = 0; i < pairs.length; i++) {
        const [eFrom, eTo] = pairs[i]
        nextEdge.set(interpEdge(r, c, eFrom), interpEdge(r, c, eTo))
      }
    }
  }

  const visited = new Set<number>()
  const loops: string[] = []
  const f = (n: number) => n.toFixed(1)

  for (const startKey of nextEdge.keys()) {
    if (visited.has(startKey)) continue
    const xs: number[] = []
    const ys: number[] = []
    let cur: number | undefined = startKey
    let guard = 0
    while (cur !== undefined && !visited.has(cur) && guard < 600) {
      visited.add(cur)
      const x = edgeX.get(cur)
      const y = edgeY.get(cur)
      if (x !== undefined && y !== undefined) {
        xs.push(x)
        ys.push(y)
      }
      cur = nextEdge.get(cur)
      guard++
    }
    const n = xs.length
    if (n < 3) continue
    const firstMidX = (xs[n - 1] + xs[0]) * 0.5
    const firstMidY = (ys[n - 1] + ys[0]) * 0.5
    const parts: string[] = [`M ${f(firstMidX)} ${f(firstMidY)}`]
    for (let i = 0; i < n; i++) {
      const ni = (i + 1) % n
      const midX = (xs[i] + xs[ni]) * 0.5
      const midY = (ys[i] + ys[ni]) * 0.5
      parts.push(`Q ${f(xs[i])} ${f(ys[i])} ${f(midX)} ${f(midY)}`)
    }
    parts.push('Z')
    loops.push(parts.join(' '))
  }

  if (loops.length === 0) {
    return { path: roundedRectPath(a, radiusA), isPureRect: true }
  }
  return { path: loops.join(' '), isPureRect: false }
}
