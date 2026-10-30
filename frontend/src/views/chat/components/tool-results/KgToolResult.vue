<template>
  <div class="kg-tool-result">
    <div class="kg-header" @click="toggleExpand">
      <div class="kg-title">
        <span class="kg-icon">🔍</span>
        <span class="kg-name">{{ toolName }}</span>
        <span class="kg-summary">{{ summary }}</span>
      </div>
      <div class="kg-toggle">
        <t-icon :name="expanded ? 'chevron-up' : 'chevron-down'" />
      </div>
    </div>
    
    <div v-if="expanded" class="kg-details">
      <!-- kg_search -->
      <template v-if="toolName === 'kg_search'">
        <div class="kg-stat">找到 {{ data.count || 0 }} 个结果</div>
        <div v-if="data.hits" class="kg-hits">
          <div v-for="(hit, i) in data.hits.slice(0, 5)" :key="i" class="kg-hit">
            <t-tag size="small" variant="outline">{{ hit.kind }}</t-tag>
            <span class="kg-hit-name">{{ hit.name }}</span>
            <span class="kg-hit-domain">{{ hit.domainName }}</span>
          </div>
          <div v-if="data.hits.length > 5" class="kg-more">还有 {{ data.hits.length - 5 }} 个结果...</div>
        </div>
      </template>

      <!-- kg_query_sql -->
      <template v-else-if="toolName === 'kg_query_sql'">
        <div class="kg-stat">查询 {{ data.object }} · 返回 {{ data.rows?.length || 0 }} 行</div>
        <div class="kg-sql">
          <div class="kg-sql-label">SQL:</div>
          <code class="kg-sql-code">{{ data.sql }}</code>
        </div>
        <div class="kg-source">
          <span class="kg-source-label">来源:</span>
          <span>{{ data.source }}</span>
        </div>
      </template>

      <!-- kg_trace_path -->
      <template v-else-if="toolName === 'kg_trace_path'">
        <div class="kg-stat">找到 {{ data.count || 0 }} 条路径</div>
        <div v-if="data.paths" class="kg-paths">
          <div v-for="(path, i) in data.paths.slice(0, 3)" :key="i" class="kg-path">
            <span v-for="(step, j) in (path as unknown[])" :key="j" class="kg-step">
              {{ step }}<span v-if="Number(j) < (path as unknown[]).length - 1" class="kg-arrow"> → </span>
            </span>
          </div>
        </div>
      </template>

      <!-- kg_get_subgraph -->
      <template v-else-if="toolName === 'kg_get_subgraph'">
        <div class="kg-stat">中心: {{ data.center }} · {{ data.nodes?.length || 0 }} 个节点 · {{ data.edges?.length || 0 }} 条边</div>
        <div class="kg-subgraph">
          <div class="kg-nodes">
            <div class="kg-label">节点:</div>
            <div v-for="node in data.nodes?.slice(0, 8)" :key="node.id" class="kg-node">
              <t-tag size="small" variant="outline">{{ node.kind }}</t-tag>
              <span>{{ node.name }}</span>
              <span class="kg-depth">深度 {{ node.depth }}</span>
            </div>
          </div>
          <div class="kg-edges">
            <div class="kg-label">关系:</div>
            <div v-for="edge in data.edges?.slice(0, 5)" :key="edge.from + edge.to" class="kg-edge">
              {{ edge.relation }}
            </div>
          </div>
        </div>
      </template>

      <!-- kg_enhance_rag -->
      <template v-else-if="toolName === 'kg_enhance_rag'">
        <div class="kg-stat">{{ data.context }}</div>
        <div v-if="data.mentionedObjects?.length" class="kg-objects">
          <div class="kg-label">涉及对象:</div>
          <t-tag v-for="obj in data.mentionedObjects" :key="obj" size="small" variant="outline">{{ obj }}</t-tag>
        </div>
        <div v-if="data.suggestions?.length" class="kg-suggestions">
          <div class="kg-label">建议:</div>
          <ul>
            <li v-for="sug in data.suggestions" :key="sug">{{ sug }}</li>
          </ul>
        </div>
      </template>

      <!-- kg_list_actions -->
      <template v-else-if="toolName === 'kg_list_actions'">
        <div class="kg-stat">{{ data.count || 0 }} 个可用动作</div>
        <div v-if="data.actions" class="kg-actions">
          <div v-for="action in data.actions.slice(0, 5)" :key="action.id" class="kg-action">
            <span class="kg-action-name">{{ action.name }}</span>
            <t-tag size="small" :theme="action.risk === 'high' ? 'danger' : action.risk === 'mid' ? 'warning' : 'default'" variant="light">
              {{ action.risk }}
            </t-tag>
          </div>
        </div>
      </template>

      <!-- kg_run_action -->
      <template v-else-if="toolName === 'kg_run_action'">
        <div class="kg-stat">执行结果: {{ data.success ? '成功' : '失败' }}</div>
        <div v-if="data.message" class="kg-message">{{ data.message }}</div>
      </template>

      <!-- 未知工具 -->
      <template v-else>
        <pre class="kg-raw">{{ JSON.stringify(data, null, 2) }}</pre>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue';

const props = defineProps<{
  toolName: string;
  data: any;
  output?: string;
}>();

const expanded = ref(false);

const summary = computed(() => {
  if (props.toolName === 'kg_search') {
    return `${props.data.count || 0} 个结果`;
  } else if (props.toolName === 'kg_query_sql') {
    return `${props.data.object} · ${props.data.rows?.length || 0} 行`;
  } else if (props.toolName === 'kg_trace_path') {
    return `${props.data.count || 0} 条路径`;
  } else if (props.toolName === 'kg_get_subgraph') {
    return `${props.data.center} · ${props.data.nodes?.length || 0} 节点`;
  } else if (props.toolName === 'kg_enhance_rag') {
    return `${props.data.mentionedObjects?.length || 0} 个对象`;
  } else if (props.toolName === 'kg_list_actions') {
    return `${props.data.count || 0} 个动作`;
  } else if (props.toolName === 'kg_run_action') {
    return props.data.success ? '成功' : '失败';
  }
  return '';
});

function toggleExpand() {
  expanded.value = !expanded.value;
}
</script>

<style scoped>
.kg-tool-result {
  border: 1px solid #e0e0e0;
  border-radius: 6px;
  margin: 8px 0;
  background: #fafafa;
}

.kg-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  cursor: pointer;
  user-select: none;
}

.kg-header:hover {
  background: #f0f0f0;
}

.kg-title {
  display: flex;
  align-items: center;
  gap: 8px;
}

.kg-icon {
  font-size: var(--app-text-xl);
}

.kg-name {
  font-weight: 500;
  color: #333;
}

.kg-summary {
  font-size: var(--app-text-sm);
  color: #666;
}

.kg-toggle {
  color: #999;
}

.kg-details {
  padding: 12px;
  border-top: 1px solid #e0e0e0;
  background: #fff;
}

.kg-stat {
  font-size: var(--app-text-md);
  color: #666;
  margin-bottom: 8px;
}

.kg-hits, .kg-paths, .kg-subgraph, .kg-actions {
  margin-top: 8px;
}

.kg-hit, .kg-path, .kg-node, .kg-edge, .kg-action {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
  font-size: var(--app-text-md);
}

.kg-hit-name {
  font-weight: 500;
}

.kg-hit-domain {
  color: #999;
  font-size: var(--app-text-sm);
}

.kg-more {
  color: #999;
  font-size: var(--app-text-sm);
  padding: 4px 0;
}

.kg-sql {
  margin: 8px 0;
}

.kg-sql-label {
  font-size: var(--app-text-sm);
  color: #666;
  margin-bottom: 4px;
}

.kg-sql-code {
  display: block;
  padding: 8px;
  background: #f5f5f5;
  border-radius: 4px;
  font-size: var(--app-text-sm);
  font-family: 'Courier New', monospace;
  overflow-x: auto;
}

.kg-source {
  font-size: var(--app-text-sm);
  color: #666;
}

.kg-source-label {
  font-weight: 500;
}

.kg-step {
  color: #333;
}

.kg-arrow {
  color: #999;
}

.kg-label {
  font-size: var(--app-text-sm);
  color: #666;
  margin-bottom: 4px;
  font-weight: 500;
}

.kg-depth {
  color: #999;
  font-size: var(--app-text-xs);
}

.kg-objects, .kg-suggestions {
  margin-top: 8px;
}

.kg-suggestions ul {
  margin: 4px 0;
  padding-left: 20px;
}

.kg-suggestions li {
  font-size: var(--app-text-sm);
  color: #666;
  padding: 2px 0;
}

.kg-message {
  padding: 8px;
  background: #f5f5f5;
  border-radius: 4px;
  font-size: var(--app-text-md);
}

.kg-raw {
  font-size: var(--app-text-sm);
  font-family: 'Courier New', monospace;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 300px;
  overflow-y: auto;
}

.kg-action-name {
  font-weight: 500;
}
</style>
