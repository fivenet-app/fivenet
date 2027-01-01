<script lang="ts" setup>
withDefaults(
    defineProps<{
        showLabel?: boolean;
    }>(),
    {
        showLabel: true,
    },
);

const notifications = useNotificationsStore();
const { doNotDisturb, accountNotificationSettingsLoaded, accountNotificationSettingsSaving } = storeToRefs(notifications);
const { accountId } = storeToRefs(useAuthStore());

onMounted(() => {
    watch(
        [accountId, accountNotificationSettingsLoaded],
        ([id, loaded]) => {
            if (id && !loaded) void notifications.loadAccountNotificationSettings();
        },
        { immediate: true },
    );
});
</script>

<template>
    <div class="inline-flex items-center gap-2">
        <USwitch
            :model-value="doNotDisturb"
            :disabled="!accountNotificationSettingsLoaded || accountNotificationSettingsSaving"
            size="lg"
            color="error"
            checked-icon="i-mdi-do-not-disturb-on"
            unchecked-icon="i-mdi-do-not-disturb-off-outline"
            :aria-label="$t('components.notifications.do_not_disturb')"
            @update:model-value="(value) => notifications.setDoNotDisturb(value === true)"
        />

        <span v-if="showLabel" class="text-sm font-medium text-default">
            {{ $t('components.notifications.do_not_disturb') }}
        </span>
    </div>
</template>
