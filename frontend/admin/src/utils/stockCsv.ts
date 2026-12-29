// Accept a single column without a header, or select the named CDK column.
export function parseStockCSV(raw: string): string[] {
  const text = raw.replace(/^\uFEFF/, '')
  const rows: string[][] = []
  let row: string[] = [],
    field = '',
    quoted = false,
    closed = false
  const finishField = () => {
    row.push(field.trim())
    field = ''
    closed = false
  }
  for (let i = 0; i < text.length; i++) {
    const c = text[i]!
    if (quoted) {
      if (c !== '"') {
        field += c
        continue
      }
      if (text[i + 1] === '"') {
        field += '"'
        i++
        continue
      }
      quoted = false
      closed = true
      continue
    }
    if (c === ',') {
      finishField()
      continue
    }
    if (c === '\r' || c === '\n') {
      if (c === '\r' && text[i + 1] === '\n') i++
      finishField()
      if (row.some(Boolean)) rows.push(row)
      row = []
      continue
    }
    if (closed && c.trim()) throw Error('csv')
    if (c === '"') {
      if (field.trim() || closed) throw Error('csv')
      field = ''
      quoted = true
    } else field += c
  }
  if (quoted) throw Error('csv')
  finishField()
  if (row.some(Boolean)) rows.push(row)
  if (!rows.length) throw Error('csv')
  const header = rows[0]!
  const indices = header
    .map((name, i) => (['secret', 'source_code', '卡密', '上游卡密', '兑换卡密'].includes(name.toLowerCase()) ? i : -1))
    .filter((i) => i >= 0)
  if (indices.length > 1 || (!indices.length && header.length !== 1)) throw Error('csv')
  const siteColumns = header
    .map((name, i) =>
      ['source_site', 'source_domain', '上游兑换站', '上游兑换站域名', '来源域名', '兑换站', '兑换站点', '兑换地址'].includes(name.toLowerCase()) ? i : -1,
    )
    .filter((i) => i >= 0)
  if (siteColumns.length > 1 || (siteColumns.length && !indices.length)) throw Error('csv')
  if (indices.length) rows.shift()
  if (rows.some((cells) => cells.length !== header.length)) throw Error('csv')
  const codes = rows.map((cells) => cells[indices[0] ?? 0] || '').filter(Boolean)
  if (!codes.length || codes.some((code) => /[\r\n]/.test(code))) throw Error('csv')
  const siteColumn = siteColumns[0]
  if (siteColumn === undefined) return codes
  const domains = new Set(
    rows
      .filter((cells) => cells[indices[0] ?? 0])
      .map((cells) => cells[siteColumn])
      .filter(Boolean),
  )
  if ([...domains].some((domain) => /[\r\n|｜;；\s]/.test(domain || ''))) throw Error('csv')
  return [...Array.from(domains, (domain) => '兑换站：' + domain), ...codes]
}
