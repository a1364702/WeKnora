import { ref, watch, type Ref } from 'vue'
import { listSkillPackages, type SkillPackage, type SkillPackageFilters } from '@/api/skill-package'
import { useAuthStore } from '@/stores/auth'

export function useSkillPackages(filters: () => SkillPackageFilters, query?: Ref<string>) {
  const auth = useAuthStore()
  const packages = ref<SkillPackage[]>([])
  const loading = ref(false)
  const failed = ref(false)
  const revision = ref(0)
  watch(
    [() => auth.effectiveTenantId, filters, () => query?.value.trim(), revision, () => auth.user?.id],
    ([tenant, scope, q, , userId], previous, onCleanup) => {
      const controller = new AbortController()
      packages.value = []
      failed.value = false
      loading.value = !!tenant
      if (!tenant) return
      const load = async () => {
        try {
          const { data } = await listSkillPackages({ ...scope, q: q || undefined }, controller.signal)
          if (!controller.signal.aborted) packages.value = data || []
        } catch {
          if (!controller.signal.aborted) failed.value = true
        } finally {
          if (!controller.signal.aborted) loading.value = false
        }
      }
      const typing = tenant === previous?.[0] && scope === previous?.[1] && q !== previous?.[2] && userId === previous?.[4]
      const timer = typing ? setTimeout(load, 220) : undefined
      onCleanup(() => {
        clearTimeout(timer)
        controller.abort()
      })
      if (!typing) void load()
    },
    { immediate: true },
  )
  return { packages, loading, failed, reload: () => revision.value++ }
}
