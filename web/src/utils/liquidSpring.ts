/**
 * Analytical damped harmonic oscillator & envelope helpers (exact 1:1 port of
 * FlClash / prism_ui SpringSimulation + riseAndFall) for locked 60/120fps motion.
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
