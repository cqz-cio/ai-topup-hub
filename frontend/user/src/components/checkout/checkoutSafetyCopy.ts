const zh = {
  brand: '交易安全', title: '下单前安全提醒', lead: '卡密一旦泄露，款项可能难以追回。',
  risksTitle: '遇到以下情况，请停止付款',
  risks: [
    '陌生人让你代买、代充，或索要卡密、验证码和订单截图。',
    '以刷单返利、兼职赚钱为由，要求先行垫款。',
    '冒充客服，以账户解冻、提现验证为由收取保证金。',
    '以投资理财或网络交友为由，诱导你点击链接付款。',
  ],
  helpTitle: '疑似诈骗怎么办？',
  help: '如发现疑似诈骗，请立即停止交易，保留相关证据，并联系平台客服或当地警方。',
  contact: '联系本站客服', ageTitle: '未成年人禁止购买与充值',
  age: '本店严禁未满 18 周岁者购买虚拟商品或充值，请勿借用他人账号下单。监护人如发现此类交易，请联系本站客服核实处理。相关责任依法认定。',
  consent: '我已年满 18 周岁，已阅读提示，并确认本人自愿购买。',
  cancel: '暂不购买', confirm: '确认下单并支付', close: '关闭安全提醒',
}

const tw: typeof zh = {
  brand: '交易安全', title: '下單前安全提醒', lead: '卡密一旦外洩，款項可能難以追回。',
  risksTitle: '遇到以下情況，請停止付款',
  risks: ['陌生人請你代買、代儲，或索取卡密、驗證碼和訂單截圖。', '以刷單返利、兼職賺錢為由，要求你先墊款。', '冒充客服，以帳戶解凍、提領驗證為由收取保證金。', '以投資理財或網路交友為由，誘導你點擊連結付款。'],
  helpTitle: '疑似詐騙怎麼辦？', help: '如發現疑似詐騙，請立即停止交易，保留相關證據，並聯絡平台客服或當地警方。',
  contact: '聯絡本站客服', ageTitle: '未成年人禁止購買與儲值',
  age: '本店嚴禁未滿 18 歲者購買虛擬商品或儲值，請勿借用他人帳號下單。監護人如發現此類交易，請聯絡本站客服核實處理。相關責任依法認定。',
  consent: '我已年滿 18 歲，已閱讀提示，並確認本人自願購買。', cancel: '暫不購買', confirm: '確認下單並付款', close: '關閉安全提醒',
}

const en: typeof zh = {
  brand: 'Transaction safety', title: 'Before you place your order', lead: 'If someone obtains your redemption code, recovering your money can be difficult.',
  risksTitle: 'Stop if any of these apply',
  risks: ['A stranger asks you to buy or top up for them, or requests a redemption code, verification code, or order screenshot.', 'A part-time job or rebate offer requires an advance payment.', 'Someone claiming to be support demands a deposit to unlock an account or verify a withdrawal.', 'An investment or online dating contact sends you a link and urges you to pay.'],
  helpTitle: 'Suspect a scam?', help: 'Stop the transaction immediately. Keep the evidence and contact store support or your local police.',
  contact: 'Contact store support', ageTitle: 'Purchases and top-ups are for adults only',
  age: 'Customers under 18 may not buy virtual items or top up here. Do not use someone else’s account to place an order. Guardians who discover such a transaction can contact store support for review. Responsibility is determined under applicable law.',
  consent: 'I am at least 18, have read this notice, and am making this purchase voluntarily.',
  cancel: 'Cancel purchase', confirm: 'Place order and pay', close: 'Close safety notice',
}

export function checkoutSafetyCopy(locale: string): typeof zh {
  return locale === 'en-US' ? en : locale === 'zh-TW' ? tw : zh
}
