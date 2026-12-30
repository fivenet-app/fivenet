import { defineStore } from 'pinia';
import type { LawBook } from '~~/gen/ts/resources/laws/laws';

export const useLawBookCacheStore = defineStore('lawBookCache', () => {
    const lawBooks = ref<{ refreshedAt: number; data: LawBook[] }>();
    let generation = 0;

    function invalidate(): void {
        generation++;
        lawBooks.value = undefined;
    }

    function getGeneration(): number {
        return generation;
    }

    function cache(data: LawBook[], requestGeneration: number): void {
        if (requestGeneration === generation) lawBooks.value = { refreshedAt: Date.now(), data };
    }

    return { lawBooks, invalidate, getGeneration, cache };
});
