import { reactive } from 'vue'

/** 业务建模助手当前页面上下文；由 DomainsPage / DomainWorkbench 更新。 */
export interface OntologyAssistantContext {
  visible: boolean
  domainId: string
  domainName: string
  tab: string
  objectId: string
  objectName: string
  /** 行内 AI 按钮带过来的预填问题；抽屉发送后清空。 */
  pendingPrompt: string
}

export const ontologyAssistant = reactive<OntologyAssistantContext>({
  visible: false,
  domainId: '',
  domainName: '',
  tab: '',
  objectId: '',
  objectName: '',
  pendingPrompt: '',
})

export function setOntologyAssistantContext(patch: Partial<OntologyAssistantContext>) {
  Object.assign(ontologyAssistant, patch)
}

export function openOntologyAssistant(prompt = '') {
  if (prompt) ontologyAssistant.pendingPrompt = prompt
  ontologyAssistant.visible = true
}

export function closeOntologyAssistant() {
  ontologyAssistant.visible = false
}