import { afterEach, describe, expect, it, vi } from 'vitest'
import { extractEffectHTML, mountEffectScene, observeBurger, previewShell } from '../modelEffectPreview'

function frameDoc() {
  return new DOMParser().parseFromString(previewShell, 'text/html')
}

describe('model effect preview', () => {
  it('extracts a complete document but does not repair missing closing tags', () => {
    const html = '<HTML lang="en"><head></head><body>Scene</body></HTML>'
    expect(extractEffectHTML('Here:\n```html\n<!doctype html>\n' + html + '\n```')).toBe(html)
    expect(extractEffectHTML('<html><body>Scene</body>')).toBeUndefined()
    expect(extractEffectHTML('<html><body>Scene</html>')).toBeUndefined()
    expect(extractEffectHTML('<html></body><body>Scene</html>')).toBeUndefined()
    expect(extractEffectHTML('<html><body>   </body></html>')).toBeUndefined()
    expect(extractEffectHTML('İ: ' + html + ' trailing text')).toBe(html)
    expect(extractEffectHTML('No output')).toBeUndefined()
  })

  it('constructs a layout-only tree inside the trusted shell', () => {
    const doc = frameDoc()
    expect(mountEffectScene(doc, `<html class="full"><head>
      <meta http-equiv="refresh" content="1"><base href="/"><link rel="stylesheet" href="/unused">
      <style>@keyframes fly{to{left:90%}} #burger{animation:fly 1s infinite}</style>
      </head><body style="min-height:100vh" onload="ignored()"><script>ignored()</script><form><input></form><img src="unused">
      <svg><circle/></svg><iframe></iframe><a href="/">link</a>
      <div id="burger" data-probe-id="test" style="height:50px" onmouseover="ignored()">
        <span class="bun" tabindex="0" data-other="no">Layer</span>
      </div></body></html>`)).toBeUndefined()
    expect(doc.head.querySelector('meta')?.content).toContain("default-src 'none'")
    expect(doc.head.querySelectorAll('meta')).toHaveLength(1)
    expect(doc.head.querySelector('style')?.textContent).toContain('@keyframes fly')
    expect(doc.documentElement.className).toBe('full')
    expect(doc.body.style.minHeight).toBe('100vh')
    expect(doc.querySelector('base,script,link,a,img,iframe,svg,form,input,[onmouseover],[onload],[tabindex],[data-other]')).toBeNull()
    expect(doc.querySelector('#burger')?.getAttribute('data-probe-id')).toBe('test')
    expect(doc.querySelector<HTMLElement>('#burger')?.style.height).toBe('50px')
    expect(doc.querySelector('.bun')?.textContent).toBe('Layer')
  })

  it('does not mount into a document without the policy, or render oversized scenes', () => {
    expect(mountEffectScene(document, '<div></div>')).toBe('blocked')
    for (const html of ['<div></div>'.repeat(701), '<div>'.repeat(50)]) {
      const doc = frameDoc()
      expect(mountEffectScene(doc, html)).toBe('tooComplex')
      expect(doc.body.childElementCount).toBe(0)
    }
  })
})

describe('browser motion checks', () => {
  afterEach(() => {
    vi.useRealTimers()
    document.body.replaceChildren()
  })

  function scene(moves = true) {
    vi.useFakeTimers()
    document.body.innerHTML = '<main><div id="burger" data-probe-id="current"></div></main>'
    const burger = document.querySelector<HTMLElement>('#burger')!
    let i = 0
    burger.getBoundingClientRect = () => {
      i += 1
      // Changing widths and left edges alone do not imply motion.
      return new DOMRect(50 - i + (moves ? i * 5 : 0), 20, 100 + 2 * i, 100)
    }
    burger.getAnimations = () => [{ playState: 'running' } as Animation]
    return burger
  }

  it('measures real horizontal movement independently of an outdated marker', () => {
    scene()
    const done = vi.fn()
    observeBurger(document, 'old', done)
    vi.advanceTimersByTime(1600)
    expect(done).toHaveBeenCalledWith({ marker: false, visible: true, animated: true, moved: true })
  })

  it('distinguishes rotation, paused animations and hidden elements from flight', () => {
    const burger = scene(false)
    const done = vi.fn()
    observeBurger(document, 'current', done)
    vi.advanceTimersByTime(1600)
    expect(done).toHaveBeenLastCalledWith({ marker: true, visible: true, animated: true, moved: false })
    burger.getAnimations = () => [{ playState: 'paused' } as Animation]
    observeBurger(document, 'current', done)
    vi.advanceTimersByTime(1600)
    expect(done).toHaveBeenLastCalledWith({ marker: true, visible: true, animated: false, moved: false })
    burger.parentElement!.style.opacity = '0'
    observeBurger(document, 'current', done)
    vi.advanceTimersByTime(1600)
    expect(done).toHaveBeenLastCalledWith({ marker: true, visible: false, animated: false, moved: false })
  })

  it('cancels sampling and rejects missing or ambiguous targets', () => {
    const burger = scene()
    const done = vi.fn()
    const stop = observeBurger(document, 'current', done)
    stop()
    vi.advanceTimersByTime(2000)
    expect(done).not.toHaveBeenCalled()
    const duplicate = document.createElement('span')
    duplicate.id = burger.id
    document.body.append(duplicate)
    observeBurger(document, 'current', done)
    expect(done).toHaveBeenLastCalledWith({ marker: false, visible: false, animated: false, moved: false })
    document.body.replaceChildren()
    observeBurger(document, 'current', done)
    expect(done).toHaveBeenCalledTimes(2)
  })
})
