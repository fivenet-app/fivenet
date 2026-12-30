import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it } from 'vitest';
import type { LawBook } from '~~/gen/ts/resources/laws/laws';
import { useLawBookCacheStore } from './lawBookCache';

describe('law book cache', () => {
    beforeEach(() => setActivePinia(createPinia()));

    it('clears cached books when invalidated', () => {
        const cache = useLawBookCacheStore();
        const books = [{ id: 1 }] as LawBook[];
        cache.cache(books, cache.getGeneration());

        cache.invalidate();

        expect(cache.lawBooks).toBeUndefined();
    });

    it('does not cache a response started before invalidation', () => {
        const cache = useLawBookCacheStore();
        const generation = cache.getGeneration();
        cache.invalidate();
        cache.cache([{ id: 1 }] as LawBook[], generation);

        expect(cache.lawBooks).toBeUndefined();
        cache.cache([{ id: 2 }] as LawBook[], cache.getGeneration());
        expect(cache.lawBooks?.data[0]?.id).toBe(2);
    });
});
