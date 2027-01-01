<script lang="ts" setup>
import NotificationPreferences from '~/components/user-settings/NotificationPreferences.vue';
import NotificationSounds from '~/components/user-settings/NotificationSounds.vue';
import { reminderTimes } from '~/types/calendar';
import { useServerUserSettingsStore } from '~/stores/server_user_settings';

const { t } = useI18n();

const serverUserSettings = useServerUserSettingsStore();
const reminders = serverUserSettings.calendarReminders;
const { activeChar } = useAuth();

watch(
    () => activeChar.value?.userId,
    async (userId) => {
        if (!userId) return;
        try {
            await serverUserSettings.loadCalendarReminders(userId);
        } catch (e) {
            handleGRPCError(e as RpcError);
        }
    },
    { immediate: true },
);

async function saveReminderTimes(times: number[]) {
    try {
        await serverUserSettings.saveCalendarReminders(times);
    } catch (e) {
        handleGRPCError(e as RpcError);
    }
}

const calendarReminderTimes = computed(() => [
    ...reminderTimes.map((n) => ({
        label:
            n === 0
                ? t('components.auth.user_settings.calendar_notifications.reminder_times.start')
                : `${n / 60} ${t('common.time_ago.minute', n / 60)}`,
        value: n,
    })),
]);
</script>

<template>
    <div class="space-y-4">
        <NotificationPreferences />

        <UPageCard
            id="user-settings-calendar-notifications"
            class="scroll-mt-24 transition-shadow target:ring-2 target:ring-primary"
            :title="$t('components.auth.user_settings.calendar_notifications.title')"
            :description="$t('components.auth.user_settings.calendar_notifications.description')"
        >
            <UFormField
                class="grid grid-cols-2 items-center gap-2"
                name="calendarNotifications"
                :label="$t('components.auth.user_settings.calendar_notifications.reminder_times.name')"
            >
                <ClientOnly>
                    <USelectMenu
                        :model-value="reminders.reminderTimes"
                        :disabled="reminders.loading || !reminders.loadedUserId"
                        class="w-full"
                        multiple
                        :items="calendarReminderTimes"
                        value-key="value"
                        @update:model-value="saveReminderTimes"
                    >
                        <template #default>
                            {{
                                reminders.reminderTimes.length > 0
                                    ? [...reminders.reminderTimes]
                                          .sort()
                                          .map(
                                              (n) =>
                                                  calendarReminderTimes.find((rt) => rt.value === n)?.label ?? $t('common.na'),
                                          )
                                          .join(', ')
                                    : $t('common.none_selected')
                            }}
                        </template>
                    </USelectMenu>
                </ClientOnly>
            </UFormField>
        </UPageCard>

        <NotificationSounds />
    </div>
</template>
