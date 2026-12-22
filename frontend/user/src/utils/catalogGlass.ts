// Only the shop's existing vector covers get a transparent catalog variant.
// Classic catalog cards and product details share these variants.
// Custom artwork keeps its original asset.
const glassCoverNames = new Set([
  'go-20261001.svg',
  'plus-20261001.svg',
  'pro5x-ph-20261016.svg',
  'pro5x-cl-20261016.svg',
  'pro10x-direct-ph-20261016.svg',
  'pro10x-renew-ph-20261016.svg',
  'pro25x-ph-20261016.svg',
  'pro25x-cl-20261016.svg',
  'pro5x-ios-20261007.svg',
  'pro20x-ios-20261007.svg',
  'codex-250-ph-20261016.svg',
  'codex-500-ph-20261016.svg',
  'codex-1000-ph-20261016.svg',
  'codex-2500-ph-20261016.svg',
  'codex-5000-ph-20261016.svg',
  'codex-25000-ph-20261016.svg',
])

// Only these generated originals have a glass counterpart. A later upload wins.
const importedCreditCovers = new Map([
  ['/uploads/catalog/ellaix-auto/codex-150-ph-c93f738b2ac6.svg', '/catalog-products/codex-glass-20261222/codex-150-ph.svg'],
  ['/uploads/catalog/ellaix-auto/codex-750-ph-8dec7de3220e.svg', '/catalog-products/codex-glass-20261222/codex-750-ph.svg'],
  ['/uploads/catalog/ellaix-auto/codex-1500-ph-195d86015978.svg', '/catalog-products/codex-glass-20261222/codex-1500-ph.svg'],
])

// Approved USD labels retain the same transparent-cover treatment in both themes.
const proUsdCovers = new Set([
  '/catalog-products/pro-usd-20261111/pro-100-ph.svg',
  '/catalog-products/pro-usd-20261111/pro-100-eg.svg',
  '/catalog-products/pro-usd-20261111/pro-200-ph.svg',
  '/catalog-products/pro-usd-20261111/pro-200-renew-ph.svg',
  '/catalog-products/pro-usd-20261111/pro-500-ph.svg',
  '/catalog-products/pro-usd-20261111/pro-500-eg.svg',
])

export function getCatalogGlassCover(image: string): string {
  const prefix = '/catalog-products/qzweb/'
  const path = image.split(/[?#]/, 1)[0] ?? ''
  if (proUsdCovers.has(path)) return path
  if (!path.startsWith(prefix)) return importedCreditCovers.get(path) ?? ''
  const name = path.slice(prefix.length)
  return glassCoverNames.has(name) ? `/catalog-products/glass-20261019/${name}` : ''
}
