import { nextTick, ref, watch, type Ref } from 'vue'
import type { Change } from '@/types/change'

export const SESSION_TITLE_MAX_LENGTH = 80

export interface SessionTitleDraft {
  original: string
  title: string
  conflict?: string
  saving?: boolean
}

export function normalizeSessionTitleDraft(value: string): string {
  return value.trim().replace(/\s+/g, ' ').slice(0, SESSION_TITLE_MAX_LENGTH)
}

export function sessionTitleConflict(error: any): string | undefined {
  if (error?.status !== 409 && error?.$httpStatus !== 409) return
  const current = error.error?.details?.conflicts?.title?.current
  if (typeof current === 'string') return current
}

export function useSessionTitleEdit(
  draft: Ref<SessionTitleDraft | undefined>,
  getTitle: () => string,
  save: (change: Change<string>) => void,
) {
  const titleInputRef = ref<HTMLInputElement | null>(null)
  const title = ref(getTitle())
  watch(getTitle, value => {
    title.value = value
  }, { flush: 'sync' })
  // 先采用冲突响应里的当前值，随后到达的回查结果可以继续更新标题。
  watch(() => draft.value?.conflict, current => {
    if (current !== undefined) title.value = current
  }, { immediate: true, flush: 'sync' })

  function resetTitleEdit(): void {
    title.value = getTitle()
    draft.value = undefined
  }

  function startTitleEdit(): void {
    draft.value ??= { original: title.value, title: title.value }
    nextTick(() => {
      titleInputRef.value?.focus()
      titleInputRef.value?.select()
    })
  }

  function cancelTitleEdit(): void {
    if (!draft.value?.saving) draft.value = undefined
  }

  function submitTitleEdit(overwrite = false): void {
    const edit = draft.value
    if (!edit || edit.saving || overwrite !== (edit.conflict !== undefined)) return
    const old = edit.conflict ?? edit.original
    const next = normalizeSessionTitleDraft(edit.title)
    if (!next || edit.title === edit.original || next === old) {
      cancelTitleEdit()
      return
    }
    edit.saving = true
    save({ old, new: next })
  }

  return { title, titleInputRef, startTitleEdit, cancelTitleEdit, submitTitleEdit, resetTitleEdit }
}
