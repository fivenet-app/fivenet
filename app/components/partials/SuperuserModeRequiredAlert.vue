<script lang="ts" setup>
import { useAuthStore } from '~/stores/auth';

const { t } = useI18n();

const authStore = useAuthStore();
const { setSuperuserMode } = authStore;

const isEnabling = ref(false);

async function enableSuperuserMode(): Promise<void> {
    if (isEnabling.value) return;

    isEnabling.value = true;
    try {
        await setSuperuserMode(true);
    } finally {
        isEnabling.value = false;
    }
}

const actions = computed(() => [
    {
        label: t('pages.settings.limiter.enable_superuser'),
        icon: 'i-mdi-square-root',
        loading: isEnabling.value,
        disabled: isEnabling.value,
        onClick: enableSuperuserMode,
    },
]);
</script>

<template>
    <UAlert
        color="warning"
        variant="subtle"
        icon="i-mdi-shield-lock-outline"
        :title="$t('pages.settings.limiter.superuser_required.title')"
        :description="$t('pages.settings.limiter.superuser_required.description')"
        :actions="actions"
    />
</template>
