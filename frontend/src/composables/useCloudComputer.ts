import { computed, watch, type Ref } from 'vue'
import type { SessionExecutionTarget } from '@/api/chat'
import { useChatResourcesStore } from '@/stores/chatResources'
import { useDeploymentCapabilitiesStore } from '@/stores/deploymentCapabilities'
import { useSettingsStore } from '@/stores/settings'
import { cloudComputerConfig } from '@/utils/composerExecution'

/** 复用聊天资源缓存解析当前空间的云桌面；解析成功不代表启动沙箱。 */
export function useCloudComputer(mode: Readonly<Ref<SessionExecutionTarget>>, onReady?: () => void) {
  const resources = useChatResourcesStore()
  const capabilities = useDeploymentCapabilitiesStore()
  const settings = useSettingsStore()
  const supported = computed(() => capabilities.isSupported('settings.sandbox.remote'))
  const config = computed(() => {
    // 资源缓存只列当前空间的沙箱，不能用同名或同 ID 配置替代跨空间智能体的配置。
    if (!supported.value || settings.selectedAgentSourceTenantId) return
    const agent = resources.agents.find(item => item.id === settings.selectedAgentId)
    return cloudComputerConfig(resources.sandboxConfigs, agent?.config?.sandbox_config_id)
  })

  watch([mode, supported], ([selected, available]) => {
    if (selected !== 'cloud' || !available) return
    void Promise.all([resources.ensureAgents(), resources.ensureSandboxConfigs()]).catch(() => undefined)
  }, { immediate: true })
  if (onReady) {
    watch([mode, config], ([selected, target]) => {
      if (selected === 'cloud' && target) onReady()
    })
  }

  return { supported, config }
}
