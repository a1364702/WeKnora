<template>
  <div>
    <ReminderTestPanel :user-id="userId" :tenant-id="tenantId" />
  </div>
</template>

<script setup lang="ts">
import ReminderTestPanel from './ReminderTestPanel.vue'

defineProps<{ userId: string; tenantId: number }>()
</script>
