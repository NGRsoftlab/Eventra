<template>
  <div class="table-toolbar">
    <div class="table-toolbar-title template-catalog-title">
      <slot name="title" />
    </div>
    <div v-if="$slots.filters" class="table-toolbar-filters">
      <slot name="filters" />
    </div>
    <div v-if="$slots.actions" class="table-toolbar-actions panel-actions">
      <slot name="actions" />
    </div>
  </div>
</template>
