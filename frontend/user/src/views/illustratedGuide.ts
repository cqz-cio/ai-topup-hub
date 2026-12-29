const guides = new Set(['gemini-pro-login', 'antigravity-sign-in', 'google-account-security'])

export function hasIllustratedGuide(slug: string, html: string) {
  return guides.has(slug) && html.includes('class="gg-article"')
}

// Keep the original link as a no-script fallback. Only local guide images can open the viewer.
export function isStepImage(href: string | null, src: string | null) {
  return !!href && href === src && /^\/assets\/guide-[a-z]+-[a-f0-9]{12}\.webp$/.test(href)
}

export function currentSection(tops: number[], line: number) {
  let index = 0
  for (let i = 0; i < tops.length; i++) {
    if (tops[i]! > line) break
    index = i
  }
  return index
}
