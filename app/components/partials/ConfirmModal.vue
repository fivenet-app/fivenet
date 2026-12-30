<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import type { ButtonProps } from '@nuxt/ui';

const props = withDefaults(
    defineProps<{
        title?: string;
        description?: string;
        cancel?: () => Promise<unknown> | unknown;
        confirm: () => Promise<unknown> | unknown;
        notifyUser?: boolean;
        onNotifyUserUpdate?: (value: boolean) => void;
        icon?: string;
        color?: ButtonProps['color'];
        iconClass?: HTMLAttributes['class'];
    }>(),
    {
        title: undefined,
        description: undefined,
        cancel: undefined,
        notifyUser: undefined,
        onNotifyUserUpdate: undefined,
        icon: 'i-mdi-warning-circle',
        color: 'error',
        iconClass: 'text-red-500 dark:text-red-400',
    },
);

const emit = defineEmits<{
    (e: 'close', v: boolean): void;
}>();

const notifyUser = ref(props.notifyUser);

watch(
    () => props.notifyUser,
    (value) => (notifyUser.value = value),
);

watch(notifyUser, (value) => {
    if (value !== undefined) props.onNotifyUserUpdate?.(value);
});

async function handleConfirm(): Promise<void> {
    await props.confirm();
    emit('close', true);
}

async function handleCancel(): Promise<void> {
    await props.cancel?.();
    emit('close', false);
}
</script>

<template>
    <UModal
        :description="props.description ?? $t('components.partials.confirm_dialog.description')"
        :ui="{ title: 'inline-flex items-center gap-2' }"
        @update:model-value="props.cancel && props.cancel()"
    >
        <template #title>
            <UIcon v-if="props.icon" :name="props.icon" class="size-6" :class="props.iconClass" />
            <span>{{ props.title ?? $t('components.partials.confirm_dialog.title') }}</span>
        </template>

        <template v-if="notifyUser !== undefined" #body>
            <USwitch v-model="notifyUser" :label="$t('components.jobs.groups.details.notify_user')" />
        </template>

        <template #footer>
            <UButton :color="props.color" :label="$t('common.confirm')" @click="handleConfirm" />
            <UButton color="neutral" :label="$t('common.cancel')" @click="handleCancel" />
        </template>
    </UModal>
</template>
