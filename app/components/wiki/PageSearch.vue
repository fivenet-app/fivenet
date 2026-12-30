<script lang="ts" setup>
import type { CommandPaletteGroup, CommandPaletteItem } from '@nuxt/ui';
import { computed } from 'vue';
import { pageToURL } from './helpers';

const appConfig = useAppConfig();

const { t } = useI18n();
const route = useRoute();

const isOpen = ref<boolean>(false);

const { listPages: listWikiPages } = await useWikiWiki();

const searchTerm = ref('');
const searchTermDebounced = debouncedRef(searchTerm, 200);
const scope = ref<'all' | 'wiki' | 'page' | 'subpages'>('all');
const wholeWordsOnly = ref(false);

const currentJob = computed(() => {
    const job = route.params.job;
    return typeof job === 'string' ? job : job?.[0];
});
const currentPageId = computed(() => {
    const id = route.params.id;
    const value = Number(typeof id === 'string' ? id : id?.[0]);
    return Number.isSafeInteger(value) && value > 0 ? value : undefined;
});
const canScopeToPage = computed(() => currentJob.value !== undefined && currentPageId.value !== undefined);

watch(canScopeToPage, (available) => {
    if (!available && scope.value !== 'all') scope.value = 'all';
});

const { data: pages, status } = useAuthedLazyAsyncData(
    'userState',
    () => `wiki-pages-search-${searchTermDebounced.value}-${scope.value}-${wholeWordsOnly.value}`,
    ({ signal }) => listPages(searchTermDebounced.value, signal),
);

async function listPages(q: string, signal: AbortSignal): Promise<CommandPaletteItem[]> {
    if (q.length < 3) return [];

    const response = await listWikiPages(
        {
            pagination: {
                offset: 0,
                pageSize: PAGINATION_PAGE_SIZE.wikiPageSearch,
            },
            rootOnly: false,
            search: q.trim().substring(0, 64),
            job: scope.value === 'all' ? undefined : currentJob.value,
            pageId: scope.value === 'page' || scope.value === 'subpages' ? currentPageId.value : undefined,
            includeDescendants: scope.value === 'subpages',
            wholeWordsOnly: wholeWordsOnly.value,
        },
        { abort: signal },
    );

    return response.pages.flatMap((page) => ({
        id: page.id,
        label: page.title,
        suffix: `${page.description} ${page.jobLabel}`,
        to: pageToURL(page),
        onSelect: () => {
            // Close the search modal when selecting an item
            isOpen.value = false;
        },
    }));
}

const groups = computed<CommandPaletteGroup[]>(() => [
    {
        id: 'pages',
        label: t('common.search'),
        items: pages.value || [],
        ignoreFilter: true,
    },
]);
</script>

<template>
    <UButton
        class="w-full"
        :icon="appConfig.ui.icons.search"
        color="neutral"
        variant="outline"
        :label="$t('common.search_field')"
        truncate
        aria-label="Search"
        v-bind="$attrs"
        @click="isOpen = !isOpen"
    />

    <UModal v-model:open="isOpen">
        <template #content>
            <ClientOnly>
                <UCommandPalette
                    v-model:search-term="searchTerm"
                    :loading="isRequestPending(status)"
                    :color-mode="false"
                    :groups="groups"
                    :placeholder="`${$t('common.search_field')}`"
                    close
                    @update:open="isOpen = false"
                >
                    <template #empty>
                        {{ $t('commandpalette.empty.title') }}
                    </template>

                    <template #footer>
                        <div class="flex flex-row items-center gap-1">
                            <div class="flex flex-1 flex-wrap items-center gap-1 p-2">
                                <UButton
                                    size="xs"
                                    :color="scope === 'all' ? 'primary' : 'neutral'"
                                    variant="subtle"
                                    @click="scope = 'all'"
                                >
                                    {{ $t('components.wiki.PageSearch.all_wikis') }}
                                </UButton>
                                <UButton
                                    v-if="canScopeToPage"
                                    size="xs"
                                    :color="scope !== 'all' ? 'primary' : 'neutral'"
                                    variant="subtle"
                                    @click="scope = 'wiki'"
                                >
                                    {{ $t('components.wiki.PageSearch.this_wiki') }}
                                </UButton>
                                <template v-if="canScopeToPage && scope !== 'all'">
                                    <UButton
                                        size="xs"
                                        :color="scope === 'wiki' ? 'primary' : 'neutral'"
                                        variant="subtle"
                                        @click="scope = 'wiki'"
                                    >
                                        {{ $t('components.wiki.PageSearch.whole_wiki') }}
                                    </UButton>
                                    <UButton
                                        size="xs"
                                        :color="scope === 'page' ? 'primary' : 'neutral'"
                                        variant="subtle"
                                        @click="scope = 'page'"
                                    >
                                        {{ $t('components.wiki.PageSearch.current_page') }}
                                    </UButton>
                                    <UButton
                                        size="xs"
                                        :color="scope === 'subpages' ? 'primary' : 'neutral'"
                                        variant="subtle"
                                        @click="scope = 'subpages'"
                                    >
                                        {{ $t('components.wiki.PageSearch.current_page_subpages') }}
                                    </UButton>
                                </template>
                            </div>

                            <div class="ms-auto px-2">
                                <UCheckbox v-model="wholeWordsOnly" :label="$t('components.wiki.PageSearch.whole_words')" />
                            </div>
                        </div>
                    </template>
                </UCommandPalette>
            </ClientOnly>
        </template>
    </UModal>
</template>
