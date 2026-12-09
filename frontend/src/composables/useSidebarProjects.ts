import { onBeforeUnmount, ref, shallowReactive, watch, type Ref } from 'vue'
import { getSessionsList, type SessionSummary } from '@/api/chat'
import { listProjects, type Project, type ProjectRequestScope } from '@/api/projects'

const PAGE_SIZE = 20

interface ProjectBranch<Row> {
  expanded: boolean
  loading: boolean
  failed: boolean
  page: number
  hasMore: boolean
  sessions: Row[]
}

/** 仅在项目展开后读取会话；切换账号或空间时取消请求并丢弃展开状态。 */
export function useSidebarProjects<Row extends { id: string }>(
  scope: Ref<ProjectRequestScope | undefined>,
  visible: Ref<boolean>,
  mapSession: (item: SessionSummary) => Row,
) {
  const projects = ref<Project[]>([])
  const branches = shallowReactive(new Map<string, ProjectBranch<Row>>())
  const loading = ref(false)
  const failed = ref(false)
  let loaded = false
  let listRequest = 0

  async function loadProjects() {
    if (!scope.value || !visible.value) return
    const request = ++listRequest
    loading.value = true
    failed.value = false
    try {
      const response = await listProjects(scope.value)
      if (request !== listRequest) return
      projects.value = response.data
      loaded = true
      const ids = new Set(projects.value.map(project => project.id))
      for (const [id, branch] of branches) {
        if (!ids.has(id)) branches.delete(id)
        else if (branch.expanded && !branch.page) void loadProjectSessions(id)
      }
    } catch {
      if (request === listRequest) failed.value = true
    } finally {
      if (request === listRequest) loading.value = false
    }
  }

  function branchFor(projectId: string): ProjectBranch<Row> {
    if (!branches.has(projectId)) {
      branches.set(projectId, shallowReactive({
        expanded: false, loading: false, failed: false, page: 0, hasMore: true, sessions: [],
      }))
    }
    return branches.get(projectId)!
  }

  async function loadProjectSessions(projectId: string, reset = false) {
    const requestScope = scope.value
    if (!requestScope) return
    let branch = branchFor(projectId)
    if (reset) {
      const { expanded } = branch
      branches.delete(projectId)
      branch = branchFor(projectId)
      branch.expanded = expanded
    }
    if (!visible.value || !branch.expanded || branch.loading || !branch.hasMore) return

    const page = branch.page + 1
    branch.loading = true
    branch.failed = false
    try {
      const response = await getSessionsList(page, PAGE_SIZE, undefined, undefined, projectId, requestScope)
      if (branches.get(projectId) !== branch) return

      const items: Row[] = response.data.map(mapSession)
      const existing = new Set(branch.sessions.map(item => item.id))
      branch.sessions = [...branch.sessions, ...items.filter(item => !existing.has(item.id))]
      branch.page = page
      branch.hasMore = items.length > 0 && page * PAGE_SIZE < response.total
    } catch {
      if (branches.get(projectId) === branch) branch.failed = true
    } finally {
      if (branches.get(projectId) === branch) branch.loading = false
    }
  }

  function expandProject(projectId: string) {
    const branch = branchFor(projectId)
    branch.expanded = true
    if (!branch.page) void loadProjectSessions(projectId)
  }

  function toggleProject(projectId: string) {
    const branch = branchFor(projectId)
    if (branch.expanded) branch.expanded = false
    else expandProject(projectId)
  }

  function refreshProjects() {
    listRequest++
    loaded = false
    loading.value = false
    for (const [id, branch] of [...branches]) {
      branches.delete(id)
      if (branch.expanded) branchFor(id).expanded = true
    }
    void loadProjects()
  }

  watch(scope, () => {
    listRequest++
    loaded = false
    loading.value = false
    failed.value = false
    projects.value = []
    branches.clear()
  }, { flush: 'sync' })

  watch([scope, visible], ([requestScope, show]) => {
    if (!requestScope || !show) return
    if (!loaded && !loading.value) void loadProjects()
    for (const [id, branch] of branches) {
      if (branch.expanded && !branch.page) void loadProjectSessions(id)
    }
  }, { immediate: true })

  onBeforeUnmount(() => {
    listRequest++
    branches.clear()
  })

  return { projects, branches, loading, failed, loadProjects, loadProjectSessions, expandProject, toggleProject, refreshProjects }
}
