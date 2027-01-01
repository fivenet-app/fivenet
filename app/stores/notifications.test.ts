import { describe, expect, it, vi } from 'vitest';
import type { AccountGroupsChanged } from '~~/gen/ts/resources/userinfo/userinfo';
import {
    handleAccountGroupsChangedEvent,
    refreshTokenForCurrentWorkContext,
    shouldAnnounceBrowserDND,
    shouldApplyAccountSettings,
    shouldRestartNotificationStream,
} from './notifications';

describe('refreshTokenForCurrentWorkContext', () => {
    it('preserves a non-superuser secondary-job context while refreshing permissions', async () => {
        const authStore = {
            isSuperuser: false,
            refreshCharacterSession: vi.fn(),
            refreshSessionJob: vi.fn().mockResolvedValue({}),
        };

        await refreshTokenForCurrentWorkContext(authStore as never);

        expect(authStore.refreshSessionJob).toHaveBeenCalledOnce();
        expect(authStore.refreshCharacterSession).not.toHaveBeenCalled();
    });

    it('uses the character refresh for a superuser context', async () => {
        const authStore = {
            isSuperuser: true,
            refreshCharacterSession: vi.fn().mockResolvedValue({ kind: 'ready' }),
            refreshSessionJob: vi.fn(),
        };

        await refreshTokenForCurrentWorkContext(authStore as never);

        expect(authStore.refreshCharacterSession).toHaveBeenCalledOnce();
        expect(authStore.refreshSessionJob).not.toHaveBeenCalled();
    });
});

describe('handleAccountGroupsChangedEvent', () => {
    function createAuthStore(
        overrides: Partial<{
            isSuperuser: boolean;
            canBeConfigAdmin: boolean;
        }> = {},
    ) {
        return {
            isSuperuser: overrides.isSuperuser ?? false,
            canBeSuperuser: overrides.isSuperuser ?? false,
            canBeConfigAdmin: overrides.canBeConfigAdmin ?? false,
            setCanBeSuperuser: vi.fn().mockReturnValue(overrides.isSuperuser ?? false),
            setAccountCanBeConfigAdmin: vi.fn(),
            refreshCharacterSession: vi.fn().mockResolvedValue({ kind: 'ready' }),
            beginQueryTransition: vi.fn(),
            commitQueryContext: vi.fn(),
        };
    }

    function createEvent(overrides: Partial<AccountGroupsChanged>): AccountGroupsChanged {
        return {
            accountId: 1,
            changedAt: undefined as never,
            canBeSuperuser: false,
            canBeConfigAdmin: false,
            newGroups: undefined,
            ...overrides,
        };
    }

    it('refreshes when config-admin is granted without a superuser change', async () => {
        const authStore = createAuthStore({
            isSuperuser: false,
            canBeConfigAdmin: false,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: false,
                canBeConfigAdmin: true,
            }),
            authStore,
            { accountOnly: false },
        );

        expect(authStore.setCanBeSuperuser).toHaveBeenCalledWith(false);
        expect(authStore.refreshCharacterSession).toHaveBeenCalledTimes(1);
        expect(authStore.beginQueryTransition).toHaveBeenCalledBefore(authStore.refreshCharacterSession);
        expect(authStore.commitQueryContext).toHaveBeenCalledAfter(authStore.refreshCharacterSession);
    });

    it('refreshes when config-admin is revoked without a superuser change', async () => {
        const authStore = createAuthStore({
            isSuperuser: true,
            canBeConfigAdmin: true,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: true,
                canBeConfigAdmin: false,
            }),
            authStore,
            { accountOnly: false },
        );

        expect(authStore.setCanBeSuperuser).toHaveBeenCalledWith(true);
        expect(authStore.refreshCharacterSession).toHaveBeenCalledTimes(1);
    });

    it('refreshes when superuser capability is revoked', async () => {
        const authStore = createAuthStore({
            isSuperuser: true,
            canBeConfigAdmin: true,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: false,
                canBeConfigAdmin: true,
            }),
            authStore,
            { accountOnly: false },
        );

        expect(authStore.setCanBeSuperuser).toHaveBeenCalledWith(false);
        expect(authStore.refreshCharacterSession).toHaveBeenCalledTimes(1);
    });

    it('does not refresh when neither capability changes', async () => {
        const authStore = createAuthStore({
            isSuperuser: false,
            canBeConfigAdmin: false,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: false,
                canBeConfigAdmin: false,
            }),
            authStore,
            { accountOnly: false },
        );

        expect(authStore.setCanBeSuperuser).toHaveBeenCalledWith(false);
        expect(authStore.refreshCharacterSession).not.toHaveBeenCalled();
    });

    it('updates account-level capabilities without reselecting a character in account-only scope', async () => {
        const authStore = createAuthStore({
            isSuperuser: false,
            canBeConfigAdmin: false,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: true,
                canBeConfigAdmin: true,
            }),
            authStore,
            { accountOnly: true },
        );

        expect(authStore.setCanBeSuperuser).toHaveBeenCalledWith(true);
        expect(authStore.setAccountCanBeConfigAdmin).toHaveBeenCalledWith(true);
        expect(authStore.refreshCharacterSession).not.toHaveBeenCalled();
    });

    it('clears account-level config-admin state before refreshing character-scoped revocations', async () => {
        const authStore = createAuthStore({
            isSuperuser: false,
            canBeConfigAdmin: true,
        });

        await handleAccountGroupsChangedEvent(
            createEvent({
                canBeSuperuser: false,
                canBeConfigAdmin: false,
            }),
            authStore,
            { accountOnly: false },
        );

        expect(authStore.setAccountCanBeConfigAdmin).toHaveBeenCalledWith(false);
        expect(authStore.refreshCharacterSession).toHaveBeenCalledTimes(1);
    });

    it('does not restart when the live stream controller has already changed', () => {
        const staleAbort = new AbortController();
        const liveAbort = new AbortController();

        staleAbort.abort();

        expect(shouldRestartNotificationStream(liveAbort, staleAbort)).toBe(false);
    });
});

describe('account notification settings synchronization', () => {
    it('accepts newer settings only for the active account', () => {
        expect(shouldApplyAccountSettings(42, 42, -1, 0)).toBe(true);
        expect(shouldApplyAccountSettings(42, 42, 4, 5)).toBe(true);
        expect(shouldApplyAccountSettings(42, 42, 5, 5)).toBe(false);
        expect(shouldApplyAccountSettings(42, 42, 5, 4)).toBe(false);
        expect(shouldApplyAccountSettings(42, 99, 0, 100)).toBe(false);
    });

    it('announces only real browser DND changes after initialization', () => {
        expect(shouldAnnounceBrowserDND(false, false, true)).toBe(false);
        expect(shouldAnnounceBrowserDND(true, false, true)).toBe(true);
        expect(shouldAnnounceBrowserDND(true, true, false)).toBe(true);
        expect(shouldAnnounceBrowserDND(true, true, true)).toBe(false);
    });
});
