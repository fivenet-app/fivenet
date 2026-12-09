<script lang="ts" setup>
import type { CommandPaletteGroup, CommandPaletteItem } from '@nuxt/ui';
import { useMailerStore } from '~/stores/mailer';
import { getMailerThreadClient } from '~~/gen/ts/clients';

const { t, d } = useI18n();

const appConfig = useAppConfig();

const isOpen = ref<boolean>(false);

const mailerStore = useMailerStore();
const { selectedEmail, selectedThread } = storeToRefs(mailerStore);

const mailerThreadClient = await getMailerThreadClient();

const searchTerm = ref('');
const searchTermDebounced = debouncedRef(searchTerm, 200);

const { data: threads, status } = useAuthedLazyAsyncData(
    'userState',
    `mailer-threads-search-${searchTermDebounced.value}`,
    ({ signal }) => searchThreads(searchTerm.value, signal),
    {
        watch: [searchTermDebounced],
    },
);

async function searchThreads(q: string, signal: AbortSignal): Promise<CommandPaletteItem[]> {
    if (q.length < 3) return [];

    try {
        const call = mailerThreadClient.searchThreads(
            {
                pagination: {
                    offset: 0,
                    pageSize: PAGINATION_PAGE_SIZE.mailerMessageSearch,
                },
                search: q.trim().substring(0, 64),
            },
            { abort: signal },
        );
        const { response } = await call;

        return response.messages.flatMap((message) => ({
            id: message.id,
            label: message.title,
            suffix: `${t('common.sender')}: ${message.sender?.email} - ${t('common.sent_at')}: ${d(toDate(message.createdAt), 'compact')}`,
            to: `/mail/${message.threadId}?email=${selectedEmail.value?.id}&msg=${message.id}`,
            active: selectedThread.value?.id === message.threadId,
            onSelect: () => {
                // Close the search modal when selecting an item
                isOpen.value = false;
            },
        }));
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

const groups = computed<CommandPaletteGroup<CommandPaletteItem>[]>(() => [
    {
        id: 'messages',
        label: searchTerm.value ? `${t('common.search')}: ${searchTerm.value}...` : t('common.search'),
        items: threads.value || [],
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
        truncate
        :aria-label="$t('common.search')"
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
                    close
                    :placeholder="`${$t('common.search_field')}`"
                    :fuse="{ resultLimit: 6, fuseOptions: { threshold: 0.1 } }"
                    @update:open="isOpen = false"
                >
                    <template #empty>
                        {{ $t('commandpalette.empty.title') }}
                    </template>
                </UCommandPalette>
            </ClientOnly>
        </template>
    </UModal>
</template>
