import { defineStore } from 'pinia';
import { getCalendarEntriesClient } from '~~/gen/ts/clients';

// The legacy local value is only used to initialize a character once.
export const useServerUserSettingsStore = defineStore('server-user-settings', () => {
    const reminderTimes = ref<number[]>([]);
    const loading = ref(false);
    const loadedUserId = ref<number | undefined>();
    let generation = 0;

    async function loadCalendarReminders(userId: number): Promise<void> {
        // The provider may request a reload while the settings page is saving.
        if (loading.value && loadedUserId.value === userId) return;
        const requestGeneration = ++generation;
        loading.value = true;
        loadedUserId.value = undefined;
        try {
            const client = await getCalendarEntriesClient();
            const { response } = await client.getCalendarReminderSettings({});
            if (requestGeneration !== generation || useAuth().activeChar.value?.userId !== userId) return;
            let times = response.reminderTimes;
            if (!response.initialized) {
                const legacyTimes = [...useSettingsStore().calendar.reminderTimes];
                const initialized = await client.setCalendarReminderSettings({
                    reminderTimes: legacyTimes,
                    initializeOnly: true,
                });
                times = initialized.response.reminderTimes;
            }
            if (requestGeneration !== generation || useAuth().activeChar.value?.userId !== userId) return;
            reminderTimes.value = times;
            loadedUserId.value = userId;
        } finally {
            if (requestGeneration === generation) loading.value = false;
        }
    }

    async function saveCalendarReminders(times: number[]): Promise<void> {
        const userId = useAuth().activeChar.value?.userId;
        if (!userId || loadedUserId.value !== userId || loading.value) return;
        const requestGeneration = ++generation;
        loading.value = true;
        try {
            const client = await getCalendarEntriesClient();
            const { response } = await client.setCalendarReminderSettings({ reminderTimes: times, initializeOnly: false });
            if (requestGeneration === generation && useAuth().activeChar.value?.userId === userId)
                reminderTimes.value = response.reminderTimes;
        } finally {
            if (requestGeneration === generation) loading.value = false;
        }
    }

    return {
        calendarReminders: reactive({ reminderTimes, loading, loadedUserId }),
        loadCalendarReminders,
        saveCalendarReminders,
    };
});
