import { describe, expect, it } from 'vitest'
import { displayOS } from '../src/lib/platform'
import { fmt, fmt1, kindLabel } from '../src/lib/format'

describe('displayOS', () => {
  it('maps the Go values the agent reports', () => {
    expect(displayOS('windows')).toBe('Windows')
    expect(displayOS('darwin')).toBe('macOS')
    expect(displayOS('linux')).toBe('Linux')
  })

  it('is case-insensitive and passes unknown values through', () => {
    expect(displayOS('Windows')).toBe('Windows')
    expect(displayOS('freebsd')).toBe('freebsd')
    expect(displayOS('')).toBe('')
  })
})

describe('kindLabel', () => {
  it('labels every planner kind', () => {
    expect(kindLabel('single')).toBe('单机全量')
    expect(kindLabel('split')).toBe('跨机切分')
    expect(kindLabel('none')).toBe('无法部署')
  })

  it('degrades gracefully', () => {
    expect(kindLabel('unknown-kind')).toBe('unknown-kind')
    expect(kindLabel(undefined)).toBe('—')
  })
})

describe('number formatting', () => {
  it('abbreviates large counts', () => {
    expect(fmt(999)).toBe('999')
    expect(fmt(1500)).toBe('1.5k')
    expect(fmt(2_400_000)).toBe('2.4M')
  })

  it('never prints NaN', () => {
    expect(fmt(Number.NaN)).toBe('0')
    expect(fmt(Number.POSITIVE_INFINITY)).toBe('0')
  })

  it('keeps one decimal only when needed', () => {
    expect(fmt1(12)).toBe('12')
    expect(fmt1(12.34)).toBe('12.3')
    expect(fmt1(Number.NaN)).toBe('0')
  })
})
