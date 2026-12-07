import type { Router } from 'vue-router'

export function openSkillPackageLink(event: MouseEvent, router: Router, openInNewTab = false) {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const link = event.target instanceof Element ? event.target.closest('a[href]') : null
  const href = link?.getAttribute('href')
  if (!href || !/^\/skill-packages\/[^/?#]+\/?$/.test(href) || link?.hasAttribute('download')) return
  event.preventDefault()
  if (openInNewTab) window.open(router.resolve(href).href, '_blank', 'noopener,noreferrer')
  else void router.push(href)
}
