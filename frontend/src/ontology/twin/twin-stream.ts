import { ref } from 'vue'
import { fetchEventSource } from '@microsoft/fetch-event-source'
import { getApiBaseUrl } from '@/utils/api-base'
import { isStreamAuthError } from '@/utils/authRefresh'

export interface TwinStreamArtifact {
  index: number
  file_name: string
  file_type: string
  file_size: number
  handle?: string
}

export interface TwinStreamResult {
  messageId: string
  finalContent: string
  artifacts: TwinStreamArtifact[]
  usage?: Record<string, any>
}

export interface TwinStreamCallbacks {
  onAnswer?: (delta: string, full: string) => void
  onTool?: (tool: string) => void
  onEvent?: (type: string, text: string) => void
}

/**
 * Drives one WeKnora agent-chat turn for Twin Studio.
 *
 * The normal chat composable is built for the conversation page and does not
 * expose message_id/artifacts, which are exactly what the scene lifecycle
 * needs to adopt the generated HTML. This panel-level stream keeps only those
 * primitives and the progress callbacks the studio renders.
 */
export function useTwinStream() {
  const streaming = ref(false)
  const error = ref('')
  let controller: AbortController | null = null

  function abort() {
    controller?.abort()
    controller = null
  }

  async function run(params: {
    sessionId: string
    agentId: string
    domainId: string
    skillNames: string[]
    query: string
    callbacks?: TwinStreamCallbacks
  }): Promise<TwinStreamResult> {
    streaming.value = true
    error.value = ''
    controller = new AbortController()
    const token = localStorage.getItem('weknora_token') || ''
    const tenantId = localStorage.getItem('weknora_selected_tenant_id') || ''
    const url = `${getApiBaseUrl()}/api/v1/agent-chat/${params.sessionId}`
    const body = JSON.stringify({
      query: params.query,
      agent_id: params.agentId,
      agent_enabled: true,
      kg_domains: params.domainId ? [params.domainId] : [],
      skill_names: params.skillNames || [],
    })
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    }
    if (tenantId) headers['X-Tenant-ID'] = tenantId

    let full = ''
    const result: TwinStreamResult = { messageId: '', finalContent: '', artifacts: [] }

    return await new Promise<TwinStreamResult>((resolve, reject) => {
      fetchEventSource(url, {
        method: 'POST',
        headers,
        body,
        signal: controller!.signal,
        openWhenHidden: true,
        async onopen(res) {
          if (!res.ok) throw new Error(`HTTP ${res.status}`)
        },
        onmessage(ev) {
          if (!ev.data) return
          let d: any
          try {
            d = JSON.parse(ev.data)
          } catch {
            return
          }
          const type = String(d.response_type || d.type || '')
          const payload = d.data || {}
          if (type === 'answer') {
            const delta = String(payload.content || d.content || '')
            if (delta) {
              full += delta
              params.callbacks?.onAnswer?.(delta, full)
            }
            return
          }
          if (type === 'tool_call') {
            const tool = String(payload.tool_name || payload.name || 'tool')
            params.callbacks?.onTool?.(tool)
            params.callbacks?.onEvent?.('tool', tool)
            return
          }
          if (type === 'complete') {
            result.messageId = String(payload.message_id || d.message_id || '')
            result.finalContent = String(payload.final_content || full || '')
            result.usage = payload.usage || d.usage
            const artifacts = payload.artifacts || d.artifacts
            if (Array.isArray(artifacts)) {
              result.artifacts = artifacts
                .filter((a: any) => a && !a.deleted_at)
                .map((a: any) => ({
                  index: Number(a.index ?? 0),
                  file_name: String(a.file_name || ''),
                  file_type: String(a.file_type || ''),
                  file_size: Number(a.file_size || 0),
                  handle: a.handle ? String(a.handle) : undefined,
                }))
            }
            resolve(result)
            return
          }
          if (type === 'error' || d.error) {
            reject(new Error(String(payload.message || d.error || 'stream error')))
          }
        },
        onerror(err) {
          reject(err instanceof Error ? err : new Error(String(err || 'stream failed')))
          throw err
        },
      }).catch((e) => reject(e instanceof Error ? e : new Error(String(e))))
    })
      .catch((e) => {
        if (isStreamAuthError(e)) error.value = '登录态失效，请重新登录'
        else error.value = e instanceof Error ? e.message : String(e)
        throw e
      })
      .finally(() => {
        streaming.value = false
        controller = null
      })
  }

  return { streaming, error, run, abort }
}