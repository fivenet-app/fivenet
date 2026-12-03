<script lang="ts" setup>
import type { NavigationMenuItem } from '@nuxt/ui';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '~/components/partials/data/DataPendingBlock.vue';
import Pagination from '~/components/partials/Pagination.vue';
import ConfirmModal from '~/components/partials/ConfirmModal.vue';
import { getDocumentsStampsClient } from '~~/gen/ts/clients';
import type { ListUsableStampsResponse } from '~~/gen/ts/services/documents/stamps';

useHead({
    title: 'pages.documents.stamps.title',
});

definePageMeta({
    title: 'pages.documents.stamps.title',
    requiresAuth: true,
    permission: 'documents.StampsService/ListUsableStamps',
});

defineProps<{
    itemsLeft: NavigationMenuItem[];
    itemsRight: NavigationMenuItem[];
}>();

const { can } = useAuth();
const overlay = useOverlay();

const stampsClient = await getDocumentsStampsClient();

const { data, status, error, refresh } = useAuthedLazyAsyncData('userState', 'documents-stamps', ({ signal }) =>
    listStamps(signal),
);

async function listStamps(signal: AbortSignal): Promise<ListUsableStampsResponse> {
    const call = stampsClient.listStamps(
        {
            includeDeleted: true,
            pagination: {
                offset: 0,
            },
        },
        { abort: signal },
    );
    const { response } = await call;

    return response;
}

async function deleteStamp(stampId: number): Promise<void> {
    try {
        const call = stampsClient.deleteStamp({ stampId });
        await call.response;
        await refresh();
    } catch (e) {
        handleGRPCError(e as RpcError);
    }
}

const confirmModal = overlay.create(ConfirmModal);
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar :title="$t('common.stamp', 2)">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <PartialsBackButton fallback-to="/documents" />

                    <UTooltip v-if="can('documents.StampsService/UpsertStamp').value" :text="$t('common.stamp')">
                        <UButton
                            trailing-icon="i-mdi-plus"
                            color="neutral"
                            variant="outline"
                            truncate
                            to="/documents/stamps/create"
                        >
                            <span class="hidden truncate sm:block">
                                {{ $t('common.stamp', 1) }}
                            </span>
                        </UButton>
                    </UTooltip>
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <DataPendingBlock v-if="isRequestPending(status)" :message="$t('common.loading', [$t('common.task', 2)])" />
            <DataErrorBlock
                v-else-if="error"
                :title="$t('common.unable_to_load', [$t('common.stamp', 2)])"
                :error="error"
                :retry="refresh"
            />
            <DataNoDataBlock v-else-if="data?.stamps.length === 0" :type="$t('common.stamp', 2)" icon="i-mdi-stamper" />

            <div v-else class="flex justify-center">
                <UPageGrid>
                    <UPageCard v-for="stamp in data?.stamps" :key="stamp.id">
                        <template #title>
                            <span>{{ stamp.name }}</span>

                            <div v-if="can('documents.StampsService/UpsertStamp').value" class="ml-auto flex gap-1">
                                <UTooltip v-if="!stamp.deletedAt" :text="$t('common.edit')">
                                    <UButton
                                        color="neutral"
                                        variant="ghost"
                                        icon="i-mdi-pencil"
                                        :to="`/documents/stamps/${stamp.id}`"
                                    />
                                </UTooltip>

                                <UTooltip :text="$t(stamp.deletedAt ? 'common.restore' : 'common.delete')">
                                    <UButton
                                        :color="stamp.deletedAt ? 'success' : 'error'"
                                        variant="ghost"
                                        :icon="stamp.deletedAt ? 'i-mdi-restore' : 'i-mdi-delete'"
                                        @click="confirmModal.open({ confirm: () => deleteStamp(stamp.id) })"
                                    />
                                </UTooltip>
                            </div>
                        </template>

                        <template #description>
                            <!-- eslint-disable-next-line vue/no-v-html -->
                            <div v-html="stamp.svgTemplate" />
                        </template>
                    </UPageCard>
                </UPageGrid>
            </div>
        </template>

        <template v-if="itemsLeft.length > 1 || itemsRight.length > 1" #footer>
            <Pagination :status="status" :refresh="refresh" hide-buttons hide-text />

            <USeparator />

            <UDashboardToolbar>
                <div class="flex min-w-0 flex-1 flex-row flex-wrap justify-between gap-2">
                    <UNavigationMenu v-if="itemsLeft.length > 0" class="-mx-1" orientation="horizontal" :items="itemsLeft" />

                    <UNavigationMenu v-if="itemsRight.length > 0" class="-mx-1" orientation="horizontal" :items="itemsRight" />
                </div>
            </UDashboardToolbar>
        </template>
    </UDashboardPanel>
</template>
