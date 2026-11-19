import { ref } from 'vue'
import { fetchEventSource } from '@microsoft/fetch-event-source'
import { getApiBaseUrl } from '@/utils/api-base'
import { isStreamAuthError } from '@/utils/authRefresh'

// 面板级智能体对话(推演指挥/孪生助手):直连 agent-chat SSE。
// 相比复用 useStream(为完整对话页设计,含重连/校验),这里只取面板要的:
// answer 增量 + complete 终文 + tool 进度回调 + 错误透出,消除轮询竞态。

export interface PanelChatCallbacks {
  onToolCall?: (tool: string, args?: Record<string, unknown>) => void
}

export function useAgentPanelChat() {
  const streaming = ref(false)
  const streamingText = ref('')
  const error = ref('')
  const stopped = ref(false)
  let current: AbortController | null = null

  // 用户主动停止:abort 当前流。推演一跑几分钟,不能中途停没法用;
  // 中断不算错误,已生成的增量原样保留、stopped 置位供调用方标注。
  function stop() {
    stopped.value = true
    current?.abort()
  }

  async function send(sessionId: string, query: string, agentId: string, kgDomains: string[], cbs?: PanelChatCallbacks): Promise<string> {
    streaming.value = true
    streamingText.value = ''
    error.value = ''
    const token = localStorage.getItem('weknora_token') || ''
    const tenantId = localStorage.getItem('weknora_selected_tenant_id') || ''
    const url = `${getApiBaseUrl()}/api/v1/agent-chat/${sessionId}`
    const body = JSON.stringify({ query, agent_id: agentId, agent_enabled: true, kg_domains: kgDomains })
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    }
    if (tenantId) headers['X-Tenant-ID'] = tenantId

    let finalContent = ''
    const runOnce = (signal: AbortSignal): Promise<string> =>
      new Promise((resolve, reject) => {
        // fetch-event-source 对 abort 是「静默 resolve」(dispose 后直接 resolve，
        // 不走 onerror)——不自己监听信号,abort 后 await 永远挂起,streaming 永不复位。
        if (signal.aborted) { resolve(streamingText.value); return }
        signal.addEventListener('abort', () => resolve(streamingText.value), { once: true })
        fetchEventSource(url, {
          method: 'POST',
          headers,
          body,
          signal,
          openWhenHidden: true,
          async onopen(res) {
            if (!res.ok) throw new Error(`HTTP ${res.status}`)
          },
          onmessage(ev) {
            if (!ev.data) return
            try {
              const d = JSON.parse(ev.data)
              if (d.response_type === 'answer' && d.content) {
                streamingText.value += d.content
              } else if (d.response_type === 'tool_call') {
                const rawArgs = d.data?.arguments
                const args = rawArgs && typeof rawArgs === 'object' ? rawArgs as Record<string, unknown> : undefined
                cbs?.onToolCall?.(String(d.data?.tool_name || d.data?.name || 'tool'), args)
              } else if (d.response_type === 'complete') {
                finalContent = String(d.data?.final_content || streamingText.value || '')
                resolve(finalContent)
              } else if (d.response_type === 'error' || d.error) {
                reject(new Error(String(d.data?.message || d.error || 'stream error')))
              }
            } catch { /* 非 JSON 心跳,忽略 */ }
          },
          onerror(err) {
            reject(err instanceof Error ? err : new Error(String(err || 'stream failed')))
            throw err // 停止重试
          },
        }).catch((e) => reject(e instanceof Error ? e : new Error(String(e))))
      })

    try {
      const ctrl = new AbortController()
      current = ctrl
      stopped.value = false
      return await runOnce(ctrl.signal)
    } catch (e) {
      if (current?.signal.aborted) {
        return streamingText.value || ''
      }
      if (isStreamAuthError(e)) {
        error.value = '登录态失效,请重新登录'
      } else {
        error.value = e instanceof Error ? e.message : String(e)
      }
      return streamingText.value || ''
    } finally {
      streaming.value = false
      current = null
    }
  }

  return { streaming, streamingText, error, stopped, send, stop }
}
