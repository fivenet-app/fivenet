<script lang="ts" setup>
import { UButton } from '#components';
import type { TableColumn } from '@nuxt/ui';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import Pagination from '~/components/partials/Pagination.vue';
import TableSortButton from '~/components/partials/TableSortButton.vue';
import JobRenameModal from '~/components/settings/jobs/JobRenameModal.vue';
import type { Job } from '~~/gen/ts/resources/jobs/jobs';

const { t } = useI18n();

const { can } = useAuth();
const canRenameJob = can('internal.Superuser/ConfigAdmin');
const overlay = useOverlay();

const settingsStore = useSettingsStore();
const { streamerMode } = storeToRefs(settingsStore);

const completorStore = useCompletorStore();
const { completeJobs } = completorStore;

const {
    data: jobs,
    error,
    status,
    refresh,
} = useAuthedLazyAsyncData('capabilities', 'settings-jobs', ({ signal }) => completeJobs({}, { abort: signal }));

const columns = computed(
    () =>
        [
            {
                id: 'expand',
                cell: ({ row }) =>
                    h(UButton, {
                        color: 'neutral',
                        variant: 'ghost',
                        icon: 'i-mdi-chevron-down',
                        square: true,
                        'aria-label': 'Expand',
                        ui: {
                            leadingIcon: ['transition-transform', row.getIsExpanded() ? 'duration-200 rotate-180' : ''],
                        },
                        onClick: () => row.toggleExpanded(),
                    }),
            },
            {
                accessorKey: 'label',
                header: ({ column }) => {
                    return h(TableSortButton, {
                        column: column,
                        label: t('common.label', 1),
                    });
                },
                meta: {
                    class: {
                        td: 'text-highlighted',
                    },
                },
            },
            {
                accessorKey: 'name',
                header: ({ column }) => {
                    return h(TableSortButton, {
                        column: column,
                        label: t('common.name'),
                    });
                },
            },
            {
                accessorKey: 'grades',
                header: t('common.rank', 2),
                cell: ({ row }) => row.original.grades.length,
            },
        ] as TableColumn<Job>[],
);

const sorting = ref([
    {
        id: 'label',
        desc: false,
    },
]);

const expanded = ref({});

const renameJobModal = overlay.create(JobRenameModal);

function openRenameJob(): void {
    renameJobModal.open({
        jobs: jobs.value ?? [],
        onRenamed: refresh,
    });
}
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar :title="$t('pages.settings.jobs.title')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <UButton
                        v-if="canRenameJob"
                        icon="i-mdi-pencil"
                        color="warning"
                        :label="$t('pages.settings.jobs.rename.action')"
                        :disabled="!jobs?.length"
                        @click="openRenameJob"
                    />
                    <PartialsBackButton fallback-to="/settings" />
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <StreamerModeAlert v-if="streamerMode" />
            <template v-else>
                <DataErrorBlock
                    v-if="error"
                    :title="$t('common.unable_to_load', [$t('common.job', 2)])"
                    :error="error"
                    :retry="refresh"
                />

                <UTable
                    v-else
                    v-model:expanded="expanded"
                    v-model:sorting="sorting"
                    class="flex-1"
                    :loading="isRequestPending(status)"
                    :columns="columns"
                    :data="jobs"
                    :empty="$t('common.not_found', [$t('common.job', 2)])"
                    :pagination-options="{ manualPagination: true }"
                    sticky
                    :ui="{ tr: 'data-[expanded=true]:bg-elevated/50' }"
                >
                    <template #expanded="{ row }">
                        <DataNoDataBlock v-if="row.original.grades.length === 0" />
                        <div v-else class="p-4">
                            <div class="mb-2 text-sm text-muted">
                                {{ $t('common.total_count') }}: {{ $t('common.ranks', row.original.grades.length) }}
                            </div>

                            <div class="flex flex-col gap-2">
                                <div
                                    v-for="grade in row.original.grades"
                                    :key="grade.grade"
                                    class="flex items-center gap-2 rounded bg-elevated px-4 py-2"
                                >
                                    <span>{{ grade.label }} ({{ grade.grade }})</span>
                                </div>
                            </div>
                        </div>
                    </template>
                </UTable>
            </template>
        </template>

        <template #footer>
            <Pagination :disabled="streamerMode" :status="status" :refresh="refresh" hide-buttons hide-text />
        </template>
    </UDashboardPanel>
</template>
