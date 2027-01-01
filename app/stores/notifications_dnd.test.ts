import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useNotificationsStore } from './notifications';

const mocks = vi.hoisted(() => ({
    account: { accountId: 42 as number | null },
    getSettings: vi.fn(),
    updateSettings: vi.fn(),
}));

vi.mock('~/stores/auth', () => ({ useAuthStore: () => mocks.account }));
vi.mock('~~/gen/ts/clients', () => ({
    getNotificationsNotificationsClient: async () => ({
        getAccountNotificationSettings: mocks.getSettings,
        updateAccountNotificationSettings: mocks.updateSettings,
    }),
}));

describe('account DND settings', () => {
    beforeEach(() => {
        setActivePinia(createPinia());
        vi.clearAllMocks();
        mocks.account.accountId = 42;
    });

    it('loads and updates browser DND without waiting for the notification stream', async () => {
        mocks.getSettings.mockResolvedValue({
            response: { settings: { browserDnd: false, discordDnd: false, discordOptIn: false, revision: 0 } },
        });
        mocks.updateSettings.mockResolvedValue({
            response: { settings: { browserDnd: true, discordDnd: false, discordOptIn: false, revision: 1 } },
        });
        const store = useNotificationsStore();

        await store.loadAccountNotificationSettings();
        expect(store.accountNotificationSettingsLoaded).toBe(true);
        expect(store.doNotDisturb).toBe(false);
        await store.setDoNotDisturb(true);
        expect(mocks.updateSettings).toHaveBeenCalledWith({ browserDnd: true });
        expect(store.doNotDisturb).toBe(true);
    });

    it('ignores a settings response after the account changes', async () => {
        let resolve!: (value: unknown) => void;
        mocks.getSettings.mockReturnValue(
            new Promise((done) => {
                resolve = done;
            }),
        );
        const store = useNotificationsStore();
        const loading = store.loadAccountNotificationSettings();
        await vi.waitFor(() => expect(mocks.getSettings).toHaveBeenCalled());
        mocks.account.accountId = 99;
        resolve({ response: { settings: { browserDnd: true, discordDnd: false, discordOptIn: false, revision: 1 } } });
        await loading;
        expect(store.accountNotificationSettingsLoaded).toBe(false);
        expect(store.doNotDisturb).toBe(false);
    });
});
