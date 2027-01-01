import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useServerUserSettingsStore } from './server_user_settings';

const mocks = vi.hoisted(() => ({
    activeChar: { value: { userId: 1 } },
    getSettings: vi.fn(),
    setSettings: vi.fn(),
}));

vi.mock('~/composables/useAuth', () => ({ useAuth: () => ({ activeChar: mocks.activeChar }) }));
vi.mock('~~/gen/ts/clients', () => ({
    getCalendarEntriesClient: async () => ({
        getCalendarReminderSettings: mocks.getSettings,
        setCalendarReminderSettings: mocks.setSettings,
    }),
}));

describe('server user calendar reminder settings', () => {
    beforeEach(() => {
        setActivePinia(createPinia());
        vi.resetAllMocks();
        mocks.activeChar.value = { userId: 1 };
        mocks.getSettings.mockResolvedValue({ response: { initialized: true, reminderTimes: [900] } });
    });

    it('does not reload over an in-progress save', async () => {
        const store = useServerUserSettingsStore();
        await store.loadCalendarReminders(1);
        let finishSave!: (value: unknown) => void;
        mocks.setSettings.mockReturnValue(
            new Promise((resolve) => {
                finishSave = resolve;
            }),
        );

        const saving = store.saveCalendarReminders([300]);
        await vi.waitFor(() => expect(mocks.setSettings).toHaveBeenCalledOnce());
        await store.loadCalendarReminders(1);
        expect(mocks.getSettings).toHaveBeenCalledOnce();
        expect(store.calendarReminders.loading).toBe(true);

        finishSave({ response: { reminderTimes: [300] } });
        await saving;
        expect(store.calendarReminders.reminderTimes).toEqual([300]);
        expect(store.calendarReminders.loading).toBe(false);
    });

    it('does not let a previous character save clear a new character load', async () => {
        const store = useServerUserSettingsStore();
        await store.loadCalendarReminders(1);
        let finishSave!: (value: unknown) => void;
        mocks.setSettings.mockReturnValue(
            new Promise((resolve) => {
                finishSave = resolve;
            }),
        );
        const saving = store.saveCalendarReminders([300]);
        await vi.waitFor(() => expect(mocks.setSettings).toHaveBeenCalledOnce());

        let finishLoad!: (value: unknown) => void;
        mocks.getSettings.mockReturnValue(
            new Promise((resolve) => {
                finishLoad = resolve;
            }),
        );
        mocks.activeChar.value = { userId: 2 };
        const loading = store.loadCalendarReminders(2);
        await vi.waitFor(() => expect(mocks.getSettings).toHaveBeenCalledTimes(2));
        finishSave({ response: { reminderTimes: [300] } });
        await saving;
        expect(store.calendarReminders.loading).toBe(true);

        finishLoad({ response: { initialized: true, reminderTimes: [60] } });
        await loading;
        expect(store.calendarReminders.reminderTimes).toEqual([60]);
        expect(store.calendarReminders.loadedUserId).toBe(2);
        expect(store.calendarReminders.loading).toBe(false);
    });
});
