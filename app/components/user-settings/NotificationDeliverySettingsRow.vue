<script lang="ts" setup>
export type NotificationDeliverySetting = 'inboxEnabled' | 'toastEnabled' | 'soundEnabled' | 'discordEnabled';

const props = defineProps<{
    label?: string;
    settings: Record<NotificationDeliverySetting, boolean>;
    pending?: boolean;
    canReset?: boolean;
    discordSupported?: boolean;
    showDiscord?: boolean;
}>();

const emit = defineEmits<{
    (e: 'update', setting: NotificationDeliverySetting, value: boolean): void;
    (e: 'reset'): void;
}>();

const settingLabels = {
    inboxEnabled: 'inbox',
    toastEnabled: 'toast',
    soundEnabled: 'sound',
    discordEnabled: 'discord',
} as const;

const settingKeys = Object.keys(settingLabels) as NotificationDeliverySetting[];
</script>

<template>
    <div :class="props.label ? 'grid gap-2 xl:grid-cols-[minmax(12rem,1fr)_minmax(32rem,2fr)] xl:items-center' : undefined">
        <div v-if="props.label" class="flex items-center gap-2 pl-7">
            <span class="text-sm text-default">{{ props.label }}</span>
        </div>

        <div class="grid grid-cols-[1rem_minmax(0,1fr)] items-start gap-x-2">
            <div class="flex h-5 items-center">
                <UTooltip v-if="props.canReset" :text="$t('common.reset')">
                    <UButton
                        color="neutral"
                        variant="ghost"
                        icon="i-mdi-restore"
                        class="p-0!"
                        size="xs"
                        :loading="props.pending"
                        :ui="{ leadingIcon: 'size-4' }"
                        @click.stop="emit('reset')"
                    />
                </UTooltip>
            </div>

            <div class="grid grid-cols-2 gap-x-4 gap-y-2 lg:grid-cols-[minmax(12rem,2fr)_repeat(3,minmax(4rem,1fr))]">
                <div v-for="setting in settingKeys" :key="setting" class="min-w-0 [overflow-wrap:anywhere]">
                    <UCheckbox
                        v-if="setting !== 'discordEnabled' || props.showDiscord !== false"
                        :model-value="props.settings[setting]"
                        :label="$t(`components.auth.user_settings.notification_delivery.${settingLabels[setting]}`)"
                        :disabled="props.pending || (setting === 'discordEnabled' && props.discordSupported === false)"
                        @click.stop
                        @update:model-value="(value) => emit('update', setting, value === true)"
                    />
                </div>
            </div>
        </div>
    </div>
</template>
