export type MentionItemType = 'kb' | 'file' | 'tag' | 'mcp' | 'skill' | 'kg_domain';

/** TDesign icon for 业务建模 domain mentions in the @-mention menu and chat chips. */
export const KG_DOMAIN_ICON = 'chart-bubble';

/** TDesign icon for Skills in the agent editor, @-mention menu, and chat chips. */
export const SKILL_ICON = 'system-code';

export interface MentionItem {
  id: string;
  name: string;
  type: MentionItemType;
  group?: string;
  description?: string;
  kbType?: 'document' | 'faq';
  count?: number;
  kbName?: string;
  kbId?: string;
  orgName?: string;
  serviceId?: string;
  serviceName?: string;
  skillName?: string;
  isAgentConfigured?: boolean;
  /** MCP catalog tool count; omitted when the service has never been synced. */
  toolCount?: number;
  catalogStale?: boolean;
  catalogSynced?: boolean;
}

export interface MentionRequestItem {
  id: string;
  name: string;
  type: MentionItemType;
  kb_type?: 'document' | 'faq';
  kb_id?: string;
  kb_name?: string;
  service_id?: string;
  skill_name?: string;
}
