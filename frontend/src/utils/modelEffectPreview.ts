// Only this constant may be used as srcdoc. The frame permits inspection by
// the parent, but neither scripts nor subresource requests from the scene.
const policy = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"
export const previewShell = `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="${policy}"></head><body></body></html>`

export function extractEffectHTML(source: string): string | undefined {
  // Ignore prose / markdown fences, but don't auto-complete truncated output.
  const start = source.search(/<html[\s>]/i)
  if (start < 0) return
  const document = source.slice(start)
  const end = /<\/html\s*>/i.exec(document)
  if (!end) return
  const html = document.slice(0, end.index + end[0].length)
  const body = /<body(?=[\s>])[^>]*>/i.exec(html)
  const close = html.search(/<\/body\s*>/i)
  if (!body || close < 0 || !html.slice(body.index + body[0].length, close).trim()) return
  return html
}

const layoutTags = new Set([
  'div', 'span', 'main', 'article', 'section', 'header', 'footer', 'aside', 'figure',
  'figcaption', 'h1', 'h2', 'h3', 'p', 'br', 'strong', 'b', 'i', 'em', 'small', 'ul', 'li'
])

function copyLayoutAttributes(source: Element, target: Element) {
  for (const name of ['class', 'id', 'data-probe-id', 'style']) {
    const value = source.getAttribute(name)
    if (value !== null) target.setAttribute(name, value)
  }
}

// Parse in inert template content, then construct *new* HTML nodes. Never
// adopt, serialize, or insert any original markup into a live document.
export function mountEffectScene(doc: Document, html: string): 'blocked' | 'tooComplex' | undefined {
  const meta = doc.head?.querySelector('meta[http-equiv="Content-Security-Policy"]')
  if (meta?.getAttribute('content') !== policy || !doc.body) return 'blocked'

  const template = doc.createElement('template')
  template.innerHTML = html
  if (template.content.querySelectorAll('*').length > 700) return 'tooComplex'

  const styles = doc.createDocumentFragment()
  const body = doc.createDocumentFragment()
  function copy(source: Node, parent: Node, depth: number): boolean {
    if (depth > 48) return false
    for (const node of source.childNodes) {
      if (node.nodeType === Node.TEXT_NODE) {
        parent.appendChild(doc.createTextNode(node.textContent ?? ''))
        continue
      }
      if (node.nodeType !== Node.ELEMENT_NODE) continue
      const element = node as Element
      if (element.namespaceURI !== 'http://www.w3.org/1999/xhtml') continue
      if (element.localName === 'style') {
        const style = doc.createElement('style')
        style.textContent = element.textContent
        styles.appendChild(style)
        continue
      }
      if (!layoutTags.has(element.localName)) continue
      const clean = doc.createElement(element.localName)
      copyLayoutAttributes(element, clean)
      if (!copy(element, clean, depth + 1)) return false
      parent.appendChild(clean)
    }
    return true
  }
  if (!copy(template.content, body, 0)) return 'tooComplex'
  // Template fragments discard the html/body elements. Preserve their layout
  // attributes (e.g. body class or CSS variables) through the same allowlist.
  for (const [target, opening] of [
    [doc.documentElement, /^<html(?=[\s>])([^>]*)>/i.exec(html)],
    [doc.body, /<body(?=[\s>])([^>]*)>/i.exec(html)]
  ] as const) {
    if (!opening?.[1]) continue
    template.innerHTML = '<div' + opening[1] + '></div>'
    const root = template.content.firstElementChild
    if (root) copyLayoutAttributes(root, target)
  }
  doc.head.appendChild(styles)
  doc.body.replaceChildren(body)
}

export interface EffectChecks {
  marker: boolean
  visible: boolean
  animated: boolean
  moved: boolean
}

// Compare the horizontal center, not a rotating element's changing edges.
// Clouds and other animated siblings must not satisfy the burger checks.
export function observeBurger(doc: Document, probeId: string, done: (checks: EffectChecks) => void) {
  const matches = doc.querySelectorAll('#burger')
  const burger = matches.length === 1 && matches[0].localName === 'div' ? matches[0] : null
  const view = doc.defaultView
  const checks: EffectChecks = {
    marker: burger?.getAttribute('data-probe-id') === probeId,
    visible: false, animated: false, moved: false
  }
  if (!burger || !view) {
    done(checks)
    return () => {}
  }

  let minX = Infinity
  let maxX = -Infinity
  let samples = 0
  const timer = setInterval(() => {
    const rect = burger.getBoundingClientRect()
    if (rect.width > 0 && rect.height > 0 && rect.right > 0 && rect.bottom > 0 &&
        rect.left < view.innerWidth && rect.top < view.innerHeight && isVisible(view, burger)) {
      checks.visible = true
      if (burger.getAnimations?.().some(animation => animation.playState === 'running')) {
        checks.animated = true
        const center = rect.left + rect.width / 2
        minX = Math.min(minX, center)
        maxX = Math.max(maxX, center)
        checks.moved = maxX - minX >= 8
      }
    }
    if (++samples >= 10) {
      clearInterval(timer)
      done(checks)
    }
  }, 160)
  return () => clearInterval(timer)
}

function isVisible(view: Window, element: Element) {
  for (let node: Element | null = element; node; node = node.parentElement) {
    const style = view.getComputedStyle(node)
    if (style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') return false
  }
  return true
}
