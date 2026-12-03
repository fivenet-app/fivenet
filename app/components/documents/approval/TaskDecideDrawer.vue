<script lang="ts" setup>
import type { FormSubmitEvent } from '@nuxt/ui';
import { z } from 'zod';
import SignaturePad from '~/components/partials/SignaturePad.vue';
import { getDocumentsApprovalClient, getDocumentsStampsClient } from '~~/gen/ts/clients';
import { type ApprovalPolicy, ApprovalTaskStatus } from '~~/gen/ts/resources/documents/approval/approval';
import type { DocumentMeta } from '~~/gen/ts/resources/documents/documents';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import type { ListUsableStampsResponse } from '~~/gen/ts/services/documents/stamps';

const props = defineProps<{
    documentId: number;
    approve: boolean;
}>();

const emits = defineEmits<{
    (e: 'update:policy', v: ApprovalPolicy): void;
    (e: 'update:docMeta', v: DocumentMeta): void;
    (e: 'close', v: boolean): void;
}>();

const policy = defineModel<ApprovalPolicy | undefined>('policy', { default: undefined });

const notifications = useNotificationsStore();

const approvalClient = await getDocumentsApprovalClient();
const stampsClient = await getDocumentsStampsClient();

const schema = z.object({
    reason: z.string().max(255).optional(),
    signature: z.string().optional(),
    stampId: z.number().int().positive().optional(),
});

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    reason: '',
    signature: undefined,
    stampId: undefined,
});

const { data: usableStamps, status: usableStampsStatus } = useAuthedLazyAsyncData(
    'userState',
    () => `documents-usable-stamps-${props.documentId}`,
    ({ signal }) => listUsableStamps(signal),
);

async function listUsableStamps(signal: AbortSignal): Promise<ListUsableStampsResponse> {
    const call = stampsClient.listUsableStamps(
        {
            documentId: props.documentId,
            pagination: { offset: 0 },
        },
        { abort: signal },
    );
    const { response } = await call;
    return response;
}

const stampItems = computed(() =>
    (usableStamps.value?.stamps ?? []).map((stamp) => ({
        label: stamp.name,
        value: stamp.id,
        svgTemplate: stamp.svgTemplate,
    })),
);

const selectedStamp = computed(() => usableStamps.value?.stamps.find((stamp) => stamp.id === state.stampId));

const isOpen = ref<boolean>(false);

const { hasUnsavedChanges, confirmLeave, syncSnapshot } = useSnapshotChanges(state);

syncSnapshot();

watch(isOpen, (newVal) => {
    if (!newVal) emits('close', false);
});

watch(
    () => state.stampId,
    (stampId) => {
        if (stampId) state.signature = undefined;
    },
);

const { submit, isSubmitting, canSubmit } = useSubmitGuard(async (values: FormSubmitEvent<Schema>) => {
    try {
        const call = approvalClient.decideApproval({
            documentId: props.documentId,
            newStatus: props.approve ? ApprovalTaskStatus.APPROVED : ApprovalTaskStatus.DECLINED,
            comment: values.data.reason ?? '',
            payloadSvg: state.stampId ? undefined : state.signature,
            stampId: state.stampId,
        });
        const { response } = await call;

        if (response.policy) emits('update:policy', response.policy);
        if (response.docMeta) emits('update:docMeta', response.docMeta);

        emits('close', true);
        isOpen.value = false;

        state.reason = '';
        state.signature = undefined;
        state.stampId = undefined;
        syncSnapshot();

        notifications.add({
            title: { key: 'notifications.action_successful.title', parameters: {} },
            description: { key: 'notifications.action_successful.content', parameters: {} },
            type: NotificationType.SUCCESS,
        });
    } catch (e) {
        handleGRPCError(e as RpcError);
    }
});

async function closeDrawer(): Promise<void> {
    if (!canSubmit.value) return;

    if (hasUnsavedChanges.value && !(await confirmLeave())) return;

    isOpen.value = false;
}
</script>

<template>
    <UDrawer
        v-model:open="isOpen"
        :title="$t('common.approve')"
        handle-only
        :dismissible="!hasUnsavedChanges && canSubmit"
        close
        :ui="{ container: 'flex-1', title: 'flex flex-row gap-2', body: 'h-full' }"
    >
        <slot />

        <template #title>
            <span class="flex-1">{{ $t(approve ? 'common.approve' : 'common.decline') }}</span>

            <UTooltip :text="$t('common.close', 1)">
                <UButton icon="i-mdi-close" color="neutral" variant="ghost" size="md" @click="closeDrawer" />
            </UTooltip>
        </template>

        <template #body>
            <div class="mx-auto w-full max-w-[80%] min-w-3/4">
                <UForm class="flex flex-1 flex-col gap-4" :schema="schema" :state="state" @submit="submit">
                    <UFormField v-if="approve" name="stampId" :label="$t('common.stamp')" :description="$t('common.optional')">
                        <USelectMenu
                            v-model="state.stampId"
                            class="w-full"
                            value-key="value"
                            clear
                            :items="stampItems"
                            :loading="isRequestPending(usableStampsStatus)"
                            :placeholder="$t('common.stamp')"
                        >
                            <template #item="{ item }">
                                <div class="flex min-w-0 items-center gap-2">
                                    <!-- eslint-disable-next-line vue/no-v-html -->
                                    <div class="stamp-option-preview" v-html="item.svgTemplate" />
                                    <span class="truncate">{{ item.label }}</span>
                                </div>
                            </template>
                        </USelectMenu>
                    </UFormField>

                    <div v-if="approve && selectedStamp" class="rounded-md border border-default bg-default p-2">
                        <!-- eslint-disable-next-line vue/no-v-html -->
                        <div class="stamp-preview" v-html="selectedStamp.svgTemplate" />
                    </div>

                    <USeparator v-if="approve && !state.stampId" :label="$t('common.or')" />

                    <UFormField
                        v-if="approve && !state.stampId"
                        class="mx-auto"
                        name="signature"
                        :label="$t('common.signature')"
                        :description="policy?.signatureRequired ? undefined : $t('common.optional')"
                        :required="policy?.signatureRequired"
                    >
                        <SignaturePad v-model="state.signature" />
                    </UFormField>

                    <UFormField name="reason" :label="$t('common.reason')" :description="$t('common.optional')">
                        <UInput v-model="state.reason" class="w-full" type="text" :placeholder="$t('common.reason')" />
                    </UFormField>

                    <UFormField>
                        <UButton
                            type="submit"
                            :color="approve ? 'success' : 'red'"
                            block
                            size="lg"
                            :label="approve ? $t('common.approve') : $t('common.decline')"
                            :icon="approve ? 'i-mdi-check-bold' : 'i-mdi-close-bold'"
                            :disabled="!canSubmit"
                            :loading="isSubmitting"
                        />
                    </UFormField>
                </UForm>
            </div>
        </template>

        <template #footer>
            <div class="mx-auto flex w-full max-w-[80%] min-w-3/4 flex-1 flex-col gap-4">
                <UFieldGroup class="w-full flex-1">
                    <UButton class="flex-1" color="neutral" block :label="$t('common.cancel')" @click="closeDrawer" />
                </UFieldGroup>
            </div>
        </template>
    </UDrawer>
</template>

<style scoped>
.stamp-option-preview {
    width: 4rem;
    height: 2rem;
}

.stamp-option-preview :deep(svg),
.stamp-preview :deep(svg) {
    width: 100%;
    height: 100%;
    max-height: 12rem;
}
</style>
