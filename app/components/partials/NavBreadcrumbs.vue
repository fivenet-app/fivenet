<script lang="ts" setup>
const { t, te } = useI18n();

const breadcrumbs = useBreadcrumbs();

const links = computed(() =>
    breadcrumbs.value.map((b) => ({ label: te(b.title) ? t(b.title) : b.title, to: b.to, icon: b?.icon })),
);
</script>

<template>
    <UBreadcrumb class="hidden md:flex" :items="links" />
</template>
