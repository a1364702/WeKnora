<template>
  <div class="sidebar-project-row" :class="{ 'is-current': current }" @contextmenu.prevent="menuOpen = true">
    <button type="button" class="sidebar-project-control" :aria-expanded="expanded"
      :aria-label="t(expanded ? 'menu.collapseProject' : 'menu.expandProject', { name: project.name })"
      @click="emit('toggle')">
      <t-icon :name="expanded ? 'chevron-down' : 'chevron-right'" size="16px" aria-hidden="true" />
    </button>
    <RouterLink class="sidebar-project-link" :to="{ name: 'projects', query: { project: project.id } }"
      :aria-current="current ? 'page' : undefined" :title="project.name">
      <t-icon :name="expanded ? 'folder-open' : 'folder'" size="16px" aria-hidden="true" />
      <span>{{ project.name }}</span>
    </RouterLink>
    <t-popup v-model:visible="menuOpen" placement="bottom-right" trigger="click" destroy-on-close
      overlay-class-name="card-more session-action-menu-popup">
      <button ref="menuTrigger" type="button" class="sidebar-project-control" :aria-expanded="menuOpen"
        :aria-label="t('menu.projectActions', { name: project.name })" @keydown.esc="dismissMenu">
        <t-icon name="ellipsis" size="16px" aria-hidden="true" />
      </button>
      <template #content>
        <div class="card-menu" @keydown.esc="dismissMenu">
          <button v-for="action in actions" :key="action.value" type="button" class="card-menu-item"
            :class="{ danger: action.value === 'remove' }" @click="chooseAction(action.value)">
            <t-icon :name="action.icon" class="icon" aria-hidden="true" />
            <span>{{ t(action.label) }}</span>
          </button>
        </div>
      </template>
    </t-popup>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import type { Project } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'
import { desktopDeviceBridge } from '@/utils/desktop-cloud'

type ProjectAction = 'new-chat' | 'home' | 'rename' | 'archive' | 'remove' | 'open-folder'

const props = defineProps<{ project: Project; expanded: boolean; current: boolean }>()
const emit = defineEmits<{ toggle: [] }>()
const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const menuOpen = ref(false)
const menuTrigger = ref<HTMLButtonElement | null>(null)

const actions = computed(() => {
  const options: { value: ProjectAction; label: string; icon: string }[] = [
    { value: 'new-chat', label: 'menu.newChat', icon: 'add' },
    { value: 'home', label: 'menu.projectHome', icon: 'home' },
  ]
  if (typeof desktopDeviceBridge()?.OpenDesktopProjectPrimaryDirectory === 'function') {
    options.push({ value: 'open-folder', label: 'menu.openProjectFolder', icon: 'folder-open' })
  }
  if (auth.hasRole('contributor')) {
    options.push(
      { value: 'rename', label: 'projects.workspace.rename', icon: 'edit-1' },
      { value: 'archive', label: 'projects.workspace.archive', icon: 'archive' },
      { value: 'remove', label: 'projects.workspace.remove', icon: 'delete' },
    )
  }
  return options
})

function dismissMenu(event: KeyboardEvent) {
  if (!menuOpen.value) return
  event.preventDefault()
  event.stopPropagation()
  menuOpen.value = false
  void nextTick(() => menuTrigger.value?.focus())
}

function chooseAction(action: ProjectAction) {
  menuOpen.value = false
  const project = props.project.id
  const query = action === 'home' || action === 'new-chat' ? { project } : { project, action }
  void router.push({ name: action === 'new-chat' ? 'globalCreatChat' : 'projects', query })
}
</script>

<style scoped lang="less">
.sidebar-project-row {
  display: flex;
  align-items: center;
  gap: 2px;
  min-height: 34px;
  padding: 0 4px 0 calc(var(--sidebar-inset-x) - 6px);
  border-radius: var(--app-radius-sm);
  color: var(--td-text-color-secondary);

  &:hover, &:focus-within {
    background: var(--td-bg-color-container-hover);
  }

  &.is-current {
    color: var(--td-brand-color);
    background: var(--td-bg-color-secondarycontainer);
  }
}

.sidebar-project-control {
  display: grid;
  place-items: center;
  flex-shrink: 0;
  width: 24px;
  height: 28px;
  padding: 0;
  border: none;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: inherit;
  cursor: pointer;

  &:hover {
    background: var(--td-bg-color-container-active);
  }
}

.sidebar-project-link {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 0;
  min-height: 32px;
  font-size: var(--app-text-sm);
  color: inherit;
  text-decoration: none;

  .t-icon {
    flex-shrink: 0;
  }

  span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}
</style>
