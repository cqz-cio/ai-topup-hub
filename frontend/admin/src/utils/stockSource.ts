const sites = new Map([
  ['cdk.bar', 'legacy'],
  ['wudi.cdk.bar', 'wudi'],
])
const siteLabel = /^(?:上游)?(?:兑换站(?:点|域名|网址|地址)?|(?:兑换|充值)(?:地址|链接|网址))[：:]\s*/i
const cardLabel = /^(?:(?:兑换)?卡密(?:cdk)?|cdk)[：:]\s*/i
const fieldBreak =
  /(?<=[ \t|｜;；])(?=(?:(?:上游)?(?:兑换站(?:点|域名|网址|地址)?|(?:兑换|充值)(?:地址|链接|网址))|(?:兑换)?卡密(?:cdk)?|cdk)[：:])/i

export function parseStockInput(raw: string) {
  const codes: string[] = []
  let provider = ''
  let invalidSite = false
  const fields = raw.split(/\r?\n/).flatMap((line) => {
    const parts = line.split(fieldBreak)
    return parts.map((part, index) =>
      index < parts.length - 1 ? part.trimEnd().replace(/[|｜;；]$/, '') : part,
    )
  })
  for (const part of fields) {
    const field = part.trim()
    if (!field) continue
    if (!siteLabel.test(field) && !/^(?:https?:\/\/|(?:wudi\.)?cdk\.bar(?:\/|$))/i.test(field)) {
      const code = field.replace(cardLabel, '').trim()
      if (code) codes.push(code)
      continue
    }
    const value = field.replace(siteLabel, '').trim()
    try {
      const url = new URL(value.includes('://') ? value : 'https://' + value)
      const found = sites.get(url.hostname)
      if (
        !found ||
        url.protocol !== 'https:' ||
        url.username ||
        url.password ||
        url.port ||
        /[\s\\]/.test(value) ||
        (provider && provider !== found)
      )
        invalidSite = true
      else provider = found
    } catch {
      invalidSite = true
    }
  }
  return { codes, provider, invalidSite }
}
