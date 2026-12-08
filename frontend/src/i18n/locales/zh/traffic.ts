export default {
  "today": "今日",
  "month": "本月",
  "clientReceived": "客户端 → sub2api",
  "clientSent": "sub2api → 客户端",
  "upstreamReceived": "上游 → sub2api",
  "upstreamSent": "sub2api → 上游",
  "scope": "按应用读写的正文及 WebSocket 消息统计，响应可能已解压；插件通道按主程序与插件之间的正文统计。不含协议头和未经过 sub2api 的直连媒体。MB/GB 按 1000 换算，与服务器流量账单口径不同。",
  "started": "采集开始",
  "loading": "加载中…",
  "column": "流量",
  "clientShort": "客户端",
  "upstreamShort": "上游",
  "staleShort": "数据可能不完整",
  "requestHint": "收发方向以 sub2api 为准：↓ 接收，↑ 发送。统计本次请求实际传输的正文，包含重试；旧记录或无法观测的流量显示 —。",
  "loadError": "流量加载失败",
  "accountHint": "今日 / 本月上游正文流量；↓ 从上游接收，↑ 向上游发送。包含失败请求和重试，约 15 秒批量保存。"
}
