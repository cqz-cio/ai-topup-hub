export interface XPriceCell {
  product_id: number
  sku_id: number
  before: string
  value: string
}

// Empty means inherit the X default (or hide), never zero or a retail amount.
export function xAmount(value: string): string | null {
  const text = value.trim()
  if (!text) return ''
  if (!/^[0-9]{1,10}(\.[0-9]{1,2})?$/.test(text) || Number(text) <= 0) return null
  return Number(text).toFixed(2)
}

export function xChanges(cells: XPriceCell[]) {
  return cells.flatMap(({ product_id, sku_id, value, before }) => {
    const after = xAmount(value)
    if (after === null) throw new Error('请输入大于 0 的金额，最多保留两位小数。')
    return before === after ? [] : [{ product_id, sku_id, before, after }]
  })
}

// Rows are [product default, ...active SKUs]. Keep the original cell so that
// edits retain the right key and compare against the exact saved price.
export function xEditorRows<T extends XPriceCell>(rows: T[]): T[] {
  if (rows.length !== 2) return rows
  const [base, sku] = rows
  // Choose by the saved value. Clearing an override must not swap inputs mid-edit.
  return [sku!.before !== '' ? sku! : base!]
}
