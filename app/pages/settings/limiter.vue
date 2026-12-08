<script lang="ts" setup>
import AttrJobList from '~/components/settings/attrs/AttrJobList.vue';
import SuperuserModeRequiredAlert from '~/components/partials/SuperuserModeRequiredAlert.vue';

useHead({
    title: 'pages.settings.limiter.title',
});

definePageMeta({
    title: 'pages.settings.limiter.title',
    requiresAuth: true,
    permission: 'internal.Superuser/CanBeSuperuser',
});

const { isSuperuser } = useAuth();
</script>

<template>
    <UDashboardPanel v-if="!isSuperuser">
        <template #header>
            <UDashboardNavbar :title="$t('pages.settings.limiter.title')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <PartialsBackButton fallback-to="/settings" />
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <div class="p-4 sm:p-6">
                <SuperuserModeRequiredAlert />
            </div>
        </template>
    </UDashboardPanel>
    <AttrJobList v-else />
</template>
