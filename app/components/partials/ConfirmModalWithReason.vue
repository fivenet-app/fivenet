<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import type { ButtonProps, FormSubmitEvent } from '@nuxt/ui';
import { z } from 'zod';

const props = withDefaults(
    defineProps<{
        title?: string;
        description?: string;
        cancel?: () => Promise<unknown> | unknown;
        confirm: (reason: string) => Promise<unknown>;
        icon?: string;
        color?: ButtonProps['color'];
        iconClass?: HTMLAttributes['class'];
    }>(),
    {
        title: undefined,
        description: undefined,
        cancel: undefined,
        icon: 'i-mdi-warning-circle',
        color: 'error',
        iconClass: 'text-red-500 dark:text-red-400',
    },
);

const emit = defineEmits<{
    (e: 'close', v: boolean): void;
}>();

const schema = z.object({
    reason: z.coerce.string().min(3).max(255),
});

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    reason: '',
});

const { hasUnsavedChanges, confirmLeave, syncSnapshot } = useSnapshotChanges(state);

const { submit, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    await props.confirm(event.data.reason);
    emit('close', true);
});

const formRef = useTemplateRef('formRef');

async function closeModal(): Promise<void> {
    if (!canSubmit.value) return;

    if (hasUnsavedChanges.value && !(await confirmLeave())) return;

    props.cancel?.();
    emit('close', false);
    syncSnapshot();
}
</script>

<template>
    <UModal
        :description="description ?? $t('components.partials.confirm_dialog.description')"
        :ui="{ title: 'inline-flex items-center gap-2' }"
        :close="false"
        :dismissible="!hasUnsavedChanges"
        @update:model-value="
            (open: boolean) => {
                if (!open) closeModal();
            }
        "
    >
        <template #title>
            <UIcon v-if="props.icon" :name="props.icon" class="size-6" :class="props.iconClass" />
            <span>{{ props.title ?? $t('components.partials.confirm_dialog.title') }}</span>
        </template>

        <template #body>
            <UForm ref="formRef" :schema="schema" :state="state" @submit="submit">
                <UFormField name="reason" :label="$t('common.reason')">
                    <UInput v-model="state.reason" class="w-full" :placeholder="$t('common.reason')" />
                </UFormField>
            </UForm>
        </template>

        <template #footer>
            <UButton :color="color" :label="$t('common.confirm')" @click="formRef?.submit()" />

            <UButton color="neutral" :label="$t('common.cancel')" @click="closeModal" />
        </template>
    </UModal>
</template>
