<script lang="ts" setup>
import type { FormSubmitEvent } from '@nuxt/ui';
import type { TypedRouteFromName } from '@typed-router';
import { z } from 'zod';
import EditorToolbar from '~/components/fabriceditor/EditorToolbar.vue';
import EditorWrapper from '~/components/fabriceditor/EditorWrapper.vue';
import AccessManager from '~/components/partials/access/AccessManager.vue';
import { enumToAccessLevelEnums, normalizeAccessEntryIds } from '~/components/partials/access/helpers';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '~/components/partials/data/DataPendingBlock.vue';
import { getDocumentsStampsClient } from '~~/gen/ts/clients';
import type { JobAccess, QualificationAccess, UserAccess } from '~~/gen/ts/resources/access/access';
import { AccessLevel } from '~~/gen/ts/resources/documents/stamps/access';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';

useHead({
    title: 'pages.documents.stamps.update',
});

definePageMeta({
    title: 'pages.documents.stamps.update',
    requiresAuth: true,
    permission: 'documents.StampsService/UpsertStamp',
    validate: async (route) => {
        route = route as TypedRouteFromName<'documents-stamps-id'>;
        // Check if the id is made up of digits
        if (typeof route.params.id !== 'string') {
            return false;
        }
        return !!(route.params.id && !isNaN(Number(route.params.id))) && Number(route.params.id) > -1;
    },
});

const { can } = useAuth();
const notifications = useNotificationsStore();

const schema = z.object({
    name: z.string().min(1).max(120),
    svgData: z.string().max(99999),
    access: z.object({
        jobs: z.custom<JobAccess>().array().max(5),
        users: z.custom<UserAccess>().array().max(0),
        qualifications: z.custom<QualificationAccess>().array().max(0),
    }),
});

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    name: '',
    svgData: '',
    access: {
        jobs: [],
        users: [],
        qualifications: [],
    },
});

const editorWrapper = useTemplateRef<InstanceType<typeof EditorWrapper>>('editorWrapper');

const stampsClient = await getDocumentsStampsClient();

async function createOrUpsertStamp(values: Schema) {
    normalizeAccessEntryIds(values.access.jobs);
    editorWrapper.value?.syncSvgData();

    try {
        const call = stampsClient.upsertStamp({
            stamp: {
                id: Number.parseInt(route.params.id as string),
                job: '',
                name: values.name,
                svgTemplate: state.svgData,
                access: values.access,
            },
        });
        const { response } = await call;

        notifications.add({
            title: { key: 'notifications.action_successful.title', parameters: {} },
            description: { key: 'notifications.action_successful.content', parameters: {} },
            type: NotificationType.SUCCESS,
        });

        return response;
    } catch (e) {
        handleGRPCError(e);
        throw e;
    }
}

const route = useRoute('documents-stamps-id');

const {
    data: stamp,
    status,
    error,
    refresh,
} = useAuthedLazyAsyncData(
    'userState',
    () => `stamp-${route.params.id}`,
    async ({ signal }) => {
        const stampsClient = await getDocumentsStampsClient();
        const { response } = await stampsClient.getStamp(
            {
                id: Number.parseInt(route.params.id as string),
            },
            { abort: signal },
        );
        return response.stamp;
    },
);

function setFromProps(): void {
    if (!stamp.value) return;

    state.name = stamp.value.name || '';
    state.svgData = stamp.value.svgTemplate || '';
    state.access = stamp.value.access ?? {
        jobs: [],
        users: [],
        qualifications: [],
    };
}

setFromProps();
watch(stamp, () => setFromProps());

const { submit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    await createOrUpsertStamp(event.data);
});
</script>

<template>
    <UForm class="flex w-full flex-1" :state="state" :schema="schema" @submit="submit">
        <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
            <template #header>
                <UDashboardNavbar :title="$t('pages.documents.stamps.update')">
                    <template #leading>
                        <UDashboardSidebarCollapse />
                    </template>

                    <template #right>
                        <PartialsBackButton fallback-to="/documents" />

                        <UTooltip v-if="can('documents.StampsService/UpsertStamp').value" :text="$t('common.save', 1)">
                            <UButton
                                type="submit"
                                trailing-icon="i-mdi-content-save"
                                color="neutral"
                                variant="outline"
                                truncate
                            >
                                <span class="hidden truncate sm:block">
                                    {{ $t('common.save', 1) }}
                                </span>
                            </UButton>
                        </UTooltip>
                    </template>
                </UDashboardNavbar>

                <UDashboardToolbar class="p-1 print:hidden">
                    <template #default>
                        <EditorToolbar />
                    </template>
                </UDashboardToolbar>
            </template>

            <template #body>
                <DataPendingBlock v-if="isRequestPending(status)" :message="$t('common.loading', [$t('common.stamp', 1)])" />
                <DataErrorBlock
                    v-else-if="error"
                    :title="$t('common.unable_to_load', [$t('common.stamp', 1)])"
                    :error="error"
                    :retry="refresh"
                />
                <DataNoDataBlock v-else-if="!stamp" :type="$t('common.stamp', 1)" icon="i-mdi-stamper" />

                <EditorWrapper
                    v-else
                    ref="editorWrapper"
                    v-model="state.svgData"
                    :max-width="900"
                    :max-height="350"
                    background-color="#ffffff"
                    disable-shape-input
                >
                    <template #sidebar-top>
                        <UCard>
                            <template #header>
                                {{ $t('pages.documents.stamps.update') }}
                            </template>

                            <UFormField name="name" :label="$t('common.name')" required>
                                <UInput v-model="state.name" class="w-full" type="text" />
                            </UFormField>

                            <UFormField name="access" :label="$t('common.access')">
                                <AccessManager
                                    v-model:jobs="state.access.jobs"
                                    :target-id="0"
                                    name="jobs"
                                    :access-types="[{ label: $t('common.job', 2), value: 'job' }]"
                                    :access-roles="enumToAccessLevelEnums(AccessLevel, 'enums.documents.stamp.AccessLevel')"
                                    hide-other-jobs
                                />
                            </UFormField>
                        </UCard>
                    </template>
                </EditorWrapper>
            </template>
        </UDashboardPanel>
    </UForm>
</template>
