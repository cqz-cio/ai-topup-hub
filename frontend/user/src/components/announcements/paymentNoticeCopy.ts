const zh = {
  label: '店铺公告', title: '微信支付暂时关闭', intro: '如需充值或付款，请联系人工客服。',
  estimate: '预计一周内恢复微信支付', note: '具体开放时间以店铺公告为准。',
  contact: '联系人工客服', browse: '继续逛店', close: '关闭公告', view: '查看', guide: '店铺公告',
}
const tw: typeof zh = {
  label: '店舖公告', title: '微信支付暫時關閉', intro: '如需儲值或付款，請聯絡人工客服。',
  estimate: '預計一週內恢復微信支付', note: '確切開放時間以店舖公告為準。',
  contact: '聯絡人工客服', browse: '繼續逛店', close: '關閉公告', view: '查看', guide: '店舖公告',
}
const en: typeof zh = {
  label: 'Store notice', title: 'WeChat Pay is temporarily unavailable', intro: 'Please contact our support team to top up or make a payment.',
  estimate: 'We expect WeChat Pay to return within a week', note: 'We’ll post an update here when it reopens.',
  contact: 'Contact support', browse: 'Keep shopping', close: 'Close notice', view: 'Read ', guide: 'the store announcement',
}
export function paymentNoticeCopy(locale: string): typeof zh {
  return locale === 'en-US' ? en : locale === 'zh-TW' ? tw : zh
}
