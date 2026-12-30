import { createPinia, disposePinia, setActivePinia } from 'pinia';
import { describe, expect, it, vi } from 'vitest';
import { useCentrumStore } from './centrum';
import { useLivemapStore } from './livemap';

const state = await vi.hoisted(async () => {
    const { ref } = await import('vue');
    return { key: ref('initial'), transitioning: ref(false) };
});

vi.mock('~/composables/useAuth', () => ({
    useAuth: () => ({ keys: { userState: state.key }, isQueryTransitioning: state.transitioning }),
}));

vi.mock('~/stores/notifications', () => ({ useNotificationsStore: () => ({ add: vi.fn() }) }));

describe.each(['centrum', 'livemap'] as const)('%s auth context watcher', (name) => {
    it('clears the projection on a committed change and stops watching on disposal', () => {
        state.key.value = 'initial';
        state.transitioning.value = false;
        const pinia = createPinia();
        setActivePinia(pinia);
        const store = name === 'centrum' ? useCentrumStore() : useLivemapStore();
        const setProjection = () => {
            if (name === 'centrum' && 'units' in store) store.units.set(1, {} as never);
            else if ('markersUsers' in store) store.markersUsers.set(1, {} as never);
        };
        const size = () => ('units' in store ? store.units.size : store.markersUsers.size);

        setProjection();
        state.transitioning.value = true;
        state.key.value = 'next';
        expect(size()).toBe(1);
        state.transitioning.value = false;
        expect(size()).toBe(0);

        setProjection();
        store.$dispose();
        state.key.value = 'another';
        expect(size()).toBe(1);
        disposePinia(pinia);
    });
});
