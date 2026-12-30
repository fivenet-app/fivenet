<script lang="ts" setup>
import { breakpointsTailwind } from '@vueuse/core';
import { canAccess } from '~/components/mailer/helpers';
import MailerThread from '~/components/mailer/MailerThread.vue';
import MessageSearch from '~/components/mailer/MessageSearch.vue';
import TemplateModal from '~/components/mailer/TemplateModal.vue';
import ThreadCreateOrUpdateModal from '~/components/mailer/ThreadCreateOrUpdateModal.vue';
import ThreadList from '~/components/mailer/ThreadList.vue';
import { HELP_GUIDE_ACTION_EVENT, type HelpGuideActionDetail } from '~/composables/useHelpGuides';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataPendingBlock from '~/components/partials/data/DataPendingBlock.vue';
import Pagination from '~/components/partials/Pagination.vue';
import { useMailerStore } from '~/stores/mailer';
import { AccessLevel } from '~~/gen/ts/resources/mailer/access/access';
import type { ListThreadsResponse } from '~~/gen/ts/services/mailer/thread';

useHead({
    title: 'common.mail',
});

definePageMeta({
    title: 'common.mail',
    requiresAuth: true,
    permission: 'mailer.MailerService/ListEmails',
});

const { t } = useI18n();

const { activeChar, isSuperuser } = useAuth();

const overlay = useOverlay();

const mailerStore = useMailerStore();
const { draft, emails, selectedEmail, selectedThread, threads, unreadThreadIds } = storeToRefs(mailerStore);

const items = computed(() => [
    {
        label: t('common.all'),
        slot: 'all' as const,
        value: 'all',
        icon: 'i-mdi-email-fast',
    },
    {
        label: t('common.unread'),
        slot: 'unread' as const,
        value: 'unread',
        icon: 'i-mdi-markunread',
    },
    {
        label: t('common.archive'),
        slot: 'archive' as const,
        value: 'archive',
        icon: 'i-mdi-archive',
    },
]);

const emptyThreadMessage = computed(() => {
    if (selectedTab.value === 'unread') return t('components.mailer.empty.unread');
    if (selectedTab.value === 'archive') return t('components.mailer.empty.archive');
    return t('components.mailer.empty.all');
});

const route = useRoute();
const router = useRouter();

const selectedTab = computed({
    get() {
        return (route.query.tab as string) || 'all';
    },
    set(tab) {
        // Hash is specified here to prevent the page from scrolling to the top
        router.push({ query: { ...route.query, tab }, hash: '#control-active-item' });
    },
});

const threadPage = useRouteQuery('threadPage', '1', { transform: Number });

const { status, error, refresh } = useAuthedLazyAsyncData(
    'userState',
    () => `mailer-threads:${selectedEmail.value?.id ?? 0}:${selectedTab.value}:${threadPage.value}`,
    ({ signal }) => loadThreads(signal),
    {
        immediate: false,
    },
);

async function loadThreads(signal: AbortSignal): Promise<ListThreadsResponse | undefined> {
    if (!selectedEmail.value?.id) return;

    if (selectedEmail.value.settings === undefined) {
        await mailerStore.getEmail(selectedEmail.value.id);
        unreadThreadIds.value = [];
    }

    const resp = await mailerStore.listThreads(
        {
            pagination: {
                offset: calculateOffset(threadPage.value, threads.value?.pagination),
            },
            emailIds: [selectedEmail.value.id],
            unread: selectedTab.value === 'unread' ? true : undefined,
            archived: selectedTab.value === 'archive' ? true : false,
        },
        true,
        { abort: signal },
    );

    return resp;
}

async function refreshFirstThreadPage(): Promise<void> {
    if (threadPage.value !== 1) {
        threadPage.value = 1;
        return;
    }

    await refresh();
}

watch(threadPage, async () => await refresh());
watch(selectedEmail, refreshFirstThreadPage);

async function selectEmailFromRoute(): Promise<void> {
    const emailId = Number(route.query.email);
    if (!Number.isInteger(emailId) || emailId <= 0) return;

    const email = emails.value.find((item) => item.id === emailId);
    if (!email) return;

    selectedEmail.value = email.settings === undefined ? await mailerStore.getEmail(email.id) : email;
}

// Reset selected thread if it's not in the filtered mails
watch(threads, () => {
    if (!threads.value?.threads.find((thread) => thread.id === selectedThread.value?.id)) {
        selectedThread.value = undefined;
    }
});

const routeParams = useRouteParams('thread');

const selectedThreadId = computed(() =>
    routeParams.value && typeof routeParams.value === 'string' ? parseInt(routeParams.value) : 0,
);

watch(selectedThreadId, async () => {
    if (selectedThreadId.value <= 0) return;

    const thread = await mailerStore.getThread(selectedThreadId.value);
    selectedThread.value = thread;
});

// Refresh threads when the selected mailbox filter changes.
watch(selectedTab, refreshFirstThreadPage);

// Set thread as query param for persistence between reloads
function updateQuery(): void {
    if (!selectedThread.value || !selectedEmail.value) {
        router.replace({
            query: route.query.tab
                ? {
                      ...route.query,
                      tab: route.query.tab,
                  }
                : {
                      ...route.query,
                  },
        });
    } else {
        // Hash is specified here to prevent the page from scrolling to the top
        router.replace({
            query: { ...route.query, thread: selectedThread.value.id },
            hash: '#',
        });
    }
}

const threadCreateOrUpdateModal = overlay.create(ThreadCreateOrUpdateModal);
const templateModal = overlay.create(TemplateModal);

watch(selectedThread, () => updateQuery());

onBeforeMount(async () => {
    await mailerStore.listEmails();
    await selectEmailFromRoute();

    if (route.query.thread) {
        selectedThread.value = await mailerStore.getThread(parseInt(route.query.thread as string));
        updateQuery();
    }

    if (route.query.to) {
        const to = (route.query.to as string).trim().toLowerCase();
        if (!draft.value.recipients.find((r) => r.label === to)) {
            draft.value.recipients.push({
                label: to,
            });
        }

        threadCreateOrUpdateModal.open({});
    }
});

watch(
    () => route.query.email,
    async () => await selectEmailFromRoute(),
);

const isMailPanelOpen = computed({
    get() {
        return !!selectedThread.value;
    },
    set(value: boolean) {
        if (!value) {
            selectedThread.value = undefined;
        }
    },
});

async function onHelpGuideAction(event: Event): Promise<void> {
    const action = event instanceof CustomEvent ? (event.detail as HelpGuideActionDetail | undefined) : undefined;
    if (action?.phase !== 'trigger') return;

    if (action.actionId === 'mailer-select-first-thread') {
        const thread = threads.value?.threads[0];
        if (thread) selectedThread.value = thread;
        return;
    }

    if (action.actionId !== 'mailer-select-first-email') return;

    const email = emails.value[0];
    if (!email) return;

    selectedEmail.value = email.settings === undefined ? await mailerStore.getEmail(email.id) : email;
}

onMounted(() => window.addEventListener(HELP_GUIDE_ACTION_EVENT, onHelpGuideAction));
onBeforeUnmount(() => window.removeEventListener(HELP_GUIDE_ACTION_EVENT, onHelpGuideAction));

const breakpoints = useBreakpoints(breakpointsTailwind);
const isMobile = breakpoints.smaller('lg');
</script>

<template>
    <UDashboardPanel
        id="mail-threads"
        :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }"
        resizable
        :default-size="28"
        :min-size="16"
        :max-size="50"
    >
        <template #header>
            <UDashboardNavbar :title="$t('common.mail')" :badge="threads?.pagination?.totalCount ?? 0">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #default>
                    <MessageSearch data-tour="mailer-search" />
                </template>

                <template #right>
                    <UTooltip
                        v-if="
                            selectedEmail &&
                            !selectedEmail.deactivated &&
                            canAccess(selectedEmail.access, selectedEmail.userId, AccessLevel.WRITE)
                        "
                        :text="$t('components.mailer.create_thread')"
                    >
                        <UButton
                            data-tour="mailer-compose"
                            color="neutral"
                            variant="outline"
                            trailing-icon="i-mdi-plus"
                            :label="$t('components.mailer.create_thread')"
                            @click="threadCreateOrUpdateModal.open({})"
                        />
                    </UTooltip>
                </template>
            </UDashboardNavbar>

            <UDashboardToolbar v-if="selectedEmail" data-tour="mailer-mailbox">
                <UInput
                    v-if="emails.length === 1"
                    class="w-full pt-1"
                    type="text"
                    disabled
                    :model-value="
                        (selectedEmail?.label && selectedEmail?.label !== ''
                            ? selectedEmail?.label + ' (' + selectedEmail.email + ')'
                            : undefined) ??
                        selectedEmail?.email ??
                        $t('common.none')
                    "
                />
                <ClientOnly v-else>
                    <USelectMenu
                        v-model="selectedEmail"
                        class="w-full pt-1"
                        :items="emails"
                        :placeholder="$t('common.mail')"
                        :search-input="{ placeholder: $t('common.search_field') }"
                        :filter-fields="['label', 'email']"
                    >
                        <template #default>
                            <span class="truncate">
                                {{
                                    (selectedEmail?.label && selectedEmail?.label !== ''
                                        ? selectedEmail?.label + ' (' + selectedEmail.email + ')'
                                        : undefined) ??
                                    selectedEmail?.email ??
                                    $t('common.none')
                                }}
                            </span>

                            <UBadge v-if="selectedEmail?.deactivated" color="error" size="xs" :label="$t('common.disabled')" />
                        </template>

                        <template #item-label="{ item }">
                            <span class="truncate">
                                {{
                                    (item?.label && item?.label !== '' ? item?.label + ' (' + item.email + ')' : undefined) ??
                                    (item?.userId === activeChar?.userId
                                        ? $t('common.personal_email') + (isSuperuser ? ' (' + item.email + ')' : '')
                                        : undefined) ??
                                    item?.email ??
                                    $t('common.none')
                                }}
                            </span>

                            <UBadge v-if="item?.deactivated" color="error" size="xs" :label="$t('common.disabled')" />
                        </template>

                        <template #empty> {{ $t('common.not_found', [$t('common.mail', 2)]) }} </template>
                    </USelectMenu>
                </ClientOnly>
            </UDashboardToolbar>

            <UDashboardToolbar v-if="selectedEmail" :ui="{ root: 'px-2 sm:px-2' }">
                <UTabs
                    v-if="!selectedEmail?.deactivated"
                    v-model="selectedTab"
                    data-tour="mailer-filters"
                    class="w-full flex-1"
                    :items="items"
                    variant="link"
                    :ui="{ trigger: ['w-full'] }"
                />
            </UDashboardToolbar>
        </template>

        <template v-if="selectedEmail" #body>
            <div class="flex min-h-0 flex-1 flex-col">
                <DataErrorBlock
                    v-if="selectedEmail.deactivated"
                    :title="$t('errors.mailer.MailerService.ErrEmailDisabled.title')"
                    :message="$t('errors.mailer.MailerService.ErrEmailDisabled.content')"
                />

                <DataPendingBlock
                    v-else-if="isRequestPending(status)"
                    :message="$t('common.loading', [$t('common.mail', 2)])"
                />

                <DataErrorBlock
                    v-else-if="error"
                    :title="$t('common.unable_to_load', [$t('common.mail', 2)])"
                    :error="error"
                    :retry="refresh"
                />

                <ThreadList
                    v-else
                    v-model="selectedThread"
                    data-tour="mailer-thread-list"
                    :threads="threads?.threads ?? []"
                    :loaded="!isRequestPending(status)"
                    :empty-message="emptyThreadMessage"
                />
            </div>
        </template>

        <template #footer>
            <Pagination
                v-if="selectedEmail && threads?.pagination"
                v-model="threadPage"
                :pagination="threads.pagination"
                :status="status"
                :refresh="refresh"
                hide-text
            />
            <UDashboardToolbar>
                <template #left>
                    <UButton
                        icon="i-mdi-email-plus"
                        color="neutral"
                        variant="outline"
                        to="/mail/manage"
                        :label="$t('pages.mailer.manage.title')"
                    />
                </template>

                <template #right>
                    <UTooltip :text="$t('common.template', 2)">
                        <UButton
                            data-tour="mailer-templates"
                            color="neutral"
                            variant="outline"
                            trailing-icon="i-mdi-file-outline"
                            @click="
                                () => {
                                    templateModal.open({});
                                }
                            "
                        >
                            <span class="hidden truncate md:block">{{ $t('common.template', 2) }}</span>
                        </UButton>
                    </UTooltip>
                </template>
            </UDashboardToolbar>
        </template>
    </UDashboardPanel>

    <MailerThread v-if="selectedThread && !isMobile" :thread-id="selectedThread.id" @close="selectedThread = undefined" />
    <div v-else class="hidden flex-1 flex-col items-center justify-center gap-2 text-dimmed lg:flex">
        <UIcon class="h-32 w-32" name="i-mdi-email-multiple" />
        <p>{{ $t('common.none_selected', [$t('common.mail')]) }}</p>
    </div>

    <ClientOnly>
        <UModal v-if="isMobile" v-model:open="isMailPanelOpen" fullscreen :ui="{ content: 'h-full' }">
            <template #content>
                <MailerThread
                    v-if="selectedThread"
                    :thread-id="selectedThread.id"
                    @close="selectedThread = undefined"
                    @refresh="refresh"
                />
            </template>
        </UModal>
    </ClientOnly>
</template>
