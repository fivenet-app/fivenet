<script lang="ts" setup>
import type { AsyncDataRequestStatus } from '#app';
import type { NavigationMenuItem } from '@nuxt/ui';
import type { ContentSurroundLink } from '@nuxt/ui/runtime/components/content/ContentSurround.vue.js';
import { emojiBlast } from '~/utils/emojiBlast';
import AccessBadges from '~/components/partials/access/AccessBadges.vue';
import ConfirmModal from '~/components/partials/ConfirmModal.vue';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '~/components/partials/data/DataPendingBlock.vue';
import DeletedAtBadge from '~/components/partials/DeletedAtBadge.vue';
import GenericTime from '~/components/partials/elements/GenericTime.vue';
import { jsonNodeToTocLinks } from '~/utils/content';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import { AccessLevel } from '~~/gen/ts/resources/wiki/access/access';
import type { Page, PageShort } from '~~/gen/ts/resources/wiki/page';
import CustomContentRenderer from '../partials/content/CustomContentRenderer.vue';
import DraftBadge from '../partials/DraftBadge.vue';
import GenericImg from '../partials/elements/GenericImg.vue';
import PageListSlideover from './PageListSlideover.vue';
import RefreshButton from '../partials/RefreshButton.vue';
import ScrollToTop from '../partials/ScrollToTop.vue';
import List from './activity/List.vue';
import { checkPageAccess, pageEditURL, pageToURL } from './helpers';
import PageSearch from './PageSearch.vue';

const props = defineProps<{
    page: Page | undefined;
    pages: PageShort[];
    navItems?: NavigationMenuItem[];
    status: AsyncDataRequestStatus;
    refresh: () => Promise<void>;
    pagesRefresh: () => Promise<void>;
    error: Error | undefined;
}>();

const { t } = useI18n();

const { can } = useAuth();

const overlay = useOverlay();

const notifications = useNotificationsStore();

const { deletePage: deleteWikiPage } = await useWikiWiki();

const confirmModal = overlay.create(ConfirmModal);

function openPageListSlideover(): void {
    if (!props.page) return;

    overlay
        .create(PageListSlideover, {
            props: {
                job: props.page.job,
                refresh: props.pagesRefresh,
            },
        })
        .open();
}

const breadcrumbs = computed(() => {
    const breadcrumbList: { label: string; icon?: string; to?: string }[] = [
        {
            label: t('common.wiki'),
            icon: 'i-mdi-home',
            to: '/wiki',
        },
    ];

    if (props.page && props.pages) {
        const addBreadcrumbs = (pages: PageShort[], currentPage: Page | PageShort) => {
            for (const page of pages) {
                if (page.id !== 0) {
                    breadcrumbList.push({
                        label: page.title || t('common.untitled'),
                        to: pageToURL(page),
                    });
                }

                if (page.id === currentPage.id) {
                    return true;
                }

                if (page.children && addBreadcrumbs(page.children, currentPage)) {
                    return true;
                }

                breadcrumbList.pop();
            }
            return false;
        };

        addBreadcrumbs(props.pages, props.page);
    } else if (!isRequestPending(props.status) && !props.page) {
        breadcrumbList.push({ label: t('pages.notfound.page_not_found') });
    }

    return breadcrumbList;
});

async function deletePage(id: number): Promise<void> {
    await deleteWikiPage(id);

    notifications.add({
        title: { key: 'notifications.action_successful.title', parameters: {} },
        description: { key: 'notifications.action_successful.content', parameters: {} },
        type: NotificationType.SUCCESS,
    });

    // If the deleted page is not the "top page", navigate to it
    if (props.pages[0] && props.page?.id !== props.pages[0].id) {
        await navigateTo({
            name: 'wiki-job-id-slug',
            params: {
                job: props.pages[0].job,
                id: props.pages[0].id,
                slug: [props.pages[0].slug ?? ''],
            },
        });
        return;
    }

    await navigateTo('/wiki');
}

const wikiService = await useWikiWiki();

const tocLinks = computed(() => props.page?.content && jsonNodeToTocLinks(props.page.content));

// UContentToc discovers headings on this Nuxt hook, including after async page data changes.
const nuxtApp = useNuxtApp();
async function refreshTocHeadings() {
    await nextTick();
    await nuxtApp.callHook('page:loading:end');
}
onMounted(refreshTocHeadings);
watch(tocLinks, refreshTocHeadings, { flush: 'post' });

const canDo = computed(() => ({
    activity:
        can('wiki.WikiService/ListPageActivity').value &&
        checkPageAccess(props.page?.access, props.page?.meta?.creator, AccessLevel.VIEW, props.page?.job),
    files:
        can('wiki.WikiService/ListPageActivity').value &&
        checkPageAccess(props.page?.access, props.page?.meta?.creator, AccessLevel.ACCESS, props.page?.job),
    movePages:
        can('wiki.WikiService/MovePage').value &&
        checkPageAccess(props.page?.access, props.page?.meta?.creator, AccessLevel.EDIT, props.page?.job),
    manage:
        can('wiki.WikiService/ListPages').value &&
        checkPageAccess(props.page?.access, props.page?.meta?.creator, AccessLevel.ACCESS, props.page?.job),
    delete:
        can('wiki.WikiService/DeletePage').value &&
        checkPageAccess(props.page?.access, props.page?.meta?.creator, AccessLevel.EDIT, props?.page?.job),
}));

const accordionItems = computed(() =>
    [
        { slot: 'access' as const, label: t('common.access'), icon: 'i-mdi-lock' },
        canDo.value.activity
            ? { slot: 'activity' as const, label: t('common.activity'), icon: 'i-mdi-comment-quote' }
            : undefined,
        canDo.value.files ? { slot: 'files' as const, label: t('common.file', 2), icon: 'i-mdi-file' } : undefined,
    ].flatMap((item) => (item !== undefined ? [item] : [])),
);

async function findSurroundingPages(
    pages: PageShort[],
    currentPage: Page | undefined,
): Promise<{ prev: PageShort | undefined; next: PageShort | undefined }> {
    if (!currentPage) return { prev: undefined, next: undefined };

    const flatPages: PageShort[] = [];
    function flattenPages(pages: PageShort[], level = 0) {
        for (const page of pages) {
            if (page.children[0] && page.children[0].id === page.id) {
                if (page.children) {
                    flattenPages(page.children, level + 1);
                }
                continue;
            }

            if (level > 0)
                flatPages.push({ ...page, title: page.title === '' ? t('common.untitled') : page.title, level: level });

            if (page.children) flattenPages(page.children, level + 1);
        }
    }

    flattenPages(pages);

    const currentIndex = flatPages.findIndex((p) => p.id === currentPage.id);
    const prev = currentIndex > 0 ? flatPages[currentIndex - 1] : undefined;
    const next = currentIndex >= 0 && currentIndex < flatPages.length - 1 ? flatPages[currentIndex + 1] : undefined;

    return { prev, next };
}

const surround = computedAsync(async () => {
    const { prev, next } = await findSurroundingPages(props.pages, props.page);

    return [
        prev
            ? {
                  id: prev.id,
                  title: prev.title || '',
                  description: prev.description ?? '',
                  path: pageToURL(prev),
              }
            : undefined,
        next
            ? {
                  id: next.id,
                  title: next.title || '',
                  description: next.description ?? '',
                  path: pageToURL(next),
              }
            : undefined,
    ];
}, []);

const scrollRef = useTemplateRef('scrollRef');
</script>

<template>
    <UDashboardPanel
        class="print-dashboard-panel"
        :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'py-0 sm:py-0 lg:py-6 gap-0 sm:gap-0' }"
    >
        <template #header>
            <UDashboardNavbar
                class="print:hidden"
                :title="`${page?.jobLabel ? page?.jobLabel + ': ' : ''}${$t('common.wiki')}`"
            >
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #default>
                    <PageSearch />
                </template>

                <template #right>
                    <PartialsBackButton fallback-to="/wiki" />

                    <UButton
                        v-if="can('wiki.WikiService/UpdatePage').value"
                        color="neutral"
                        variant="outline"
                        trailing-icon="i-mdi-plus"
                        @click="wikiService.createPage(page?.parentId ?? page?.id)"
                    >
                        <span class="hidden truncate sm:block">
                            {{ $t('common.page') }}
                        </span>
                    </UButton>
                </template>
            </UDashboardNavbar>

            <UDashboardToolbar class="flex lg:hidden print:hidden">
                <template #default>
                    <PageSearch />
                </template>
            </UDashboardToolbar>
        </template>

        <template #body>
            <UPage ref="scrollRef" class="print-wiki-page" :ui="{ root: 'lg:gap-4' }">
                <template #left>
                    <div class="print:hidden">
                        <slot name="left" />
                    </div>
                </template>

                <UPage class="print-wiki-content" data-tour="wiki-content" :ui="{ root: 'lg:gap-4' }">
                    <UNavigationMenu
                        data-tour="wiki-sidebar"
                        class="mt-4 lg:hidden print:hidden"
                        :items="navItems"
                        orientation="vertical"
                    />

                    <UBreadcrumb
                        class="pt-4 lg:pt-0 print:hidden"
                        :items="breadcrumbs"
                        :ui="{
                            list: 'flex flex-wrap items-center gap-x-1.5 gap-y-1',
                            linkLabel: 'line-clamp-2 break-words whitespace-normal',
                        }"
                    />

                    <DataPendingBlock v-if="isRequestPending(status)" :message="$t('common.loading', [$t('common.page')])" />
                    <DataErrorBlock
                        v-else-if="error"
                        :title="$t('common.unable_to_load', [$t('common.page')])"
                        :error="error"
                        :retry="refresh"
                    />

                    <template v-else-if="!page">
                        <UPageHero
                            :title="$t('pages.notfound.page_not_found')"
                            :description="$t('pages.notfound.fun_error')"
                            :links="[
                                {
                                    label: $t('common.back'),
                                    icon: 'i-mdi-arrow-back',
                                    size: 'md',
                                    color: 'gray',
                                    variant: 'ghost',
                                    onClick: () => useRouter().back(),
                                },
                                { label: $t('common.wiki'), icon: 'i-mdi-home', size: 'md', to: '/wiki' },
                            ]"
                            :ui="{ title: 'text-3xl sm:text-4xl' }"
                        >
                            <template #headline>
                                <UBadge
                                    color="neutral"
                                    variant="solid"
                                    size="lg"
                                    :label="$t('pages.notfound.error')"
                                    @click="
                                        emojiBlast({
                                            emojis: ['😵‍💫', '🔍', '🔎', '👀'],
                                        })
                                    "
                                />
                            </template>
                        </UPageHero>
                    </template>

                    <template v-else>
                        <UPageHeader
                            v-if="page?.meta"
                            :title="!page.meta.title ? $t('common.untitled') : page.meta.title"
                            :ui="{ root: 'py-4', wrapper: 'py-4', title: 'sm:text-5xl' + (!page.meta.title ? ' italic' : '') }"
                        >
                            <template #links>
                                <div class="flex gap-1 print:hidden">
                                    <RefreshButton :loading="isRequestPending(status)" icon-only @click="() => refresh()" />

                                    <UTooltip v-if="canDo.movePages" :text="$t('common.change_order')">
                                        <UButton
                                            color="neutral"
                                            icon="i-mdi-swap-vertical"
                                            variant="outline"
                                            @click="openPageListSlideover"
                                        />
                                    </UTooltip>

                                    <UTooltip v-if="canDo.manage" :text="$t('common.edit')">
                                        <UButton color="neutral" icon="i-mdi-pencil" :to="pageEditURL(page)" />
                                    </UTooltip>

                                    <UTooltip
                                        v-if="canDo.delete"
                                        :text="!page.meta.deletedAt ? $t('common.delete') : $t('common.restore')"
                                    >
                                        <UButton
                                            :color="!page.meta.deletedAt ? 'error' : 'success'"
                                            :icon="!page.meta.deletedAt ? 'i-mdi-delete' : 'i-mdi-restore'"
                                            @click="
                                                confirmModal.open({
                                                    confirm: async () => page && deletePage(page.id),
                                                })
                                            "
                                        />
                                    </UTooltip>
                                </div>
                            </template>

                            <template v-if="page.meta.updatedAt || page.meta.deletedAt" #description>
                                <div class="flex snap-x flex-row flex-wrap gap-2 overflow-x-auto pb-3 sm:pb-0">
                                    <UBadge
                                        v-if="page.meta.createdAt"
                                        class="inline-flex gap-1"
                                        color="neutral"
                                        icon="i-mdi-calendar"
                                        size="md"
                                    >
                                        {{ $t('common.created') }}
                                        <GenericTime :value="page.meta.createdAt" type="long" />
                                    </UBadge>

                                    <UBadge
                                        v-if="page.meta.updatedAt"
                                        class="inline-flex gap-1"
                                        color="neutral"
                                        icon="i-mdi-calendar-edit"
                                        size="md"
                                    >
                                        {{ $t('common.updated') }}
                                        <GenericTime :value="page.meta.updatedAt" type="long" />
                                    </UBadge>

                                    <DeletedAtBadge
                                        v-if="page.meta.deletedAt"
                                        size="md"
                                        :deleted-at="page.meta.deletedAt"
                                        type="long"
                                    />

                                    <DraftBadge v-if="page.meta.draft" />

                                    <UBadge
                                        v-if="page.meta.public"
                                        class="inline-flex gap-1"
                                        color="neutral"
                                        icon="i-mdi-earth"
                                        :label="$t('common.public')"
                                        size="md"
                                    />

                                    <UBadge
                                        v-if="page.meta.startpage"
                                        class="inline-flex gap-1"
                                        color="neutral"
                                        icon="i-mdi-home"
                                        size="md"
                                        :label="$t('common.startpage')"
                                    />
                                </div>

                                <p v-if="page.meta.description" class="mt-4">{{ page.meta.description }}</p>
                            </template>
                        </UPageHeader>

                        <UPageBody v-if="page.content">
                            <div
                                class="print-content mx-auto w-full max-w-(--breakpoint-xl) rounded-lg bg-content p-4 break-words"
                            >
                                <CustomContentRenderer :value="page.content" :placeholder="$t('common.no_content')" />
                            </div>

                            <template v-if="surround.filter((s) => s !== undefined).length > 0">
                                <USeparator class="my-2 print:hidden" />

                                <div class="print:hidden">
                                    <UContentSurround
                                        :surround="surround as ContentSurroundLink[]"
                                        prev-icon="i-mdi-arrow-left"
                                        next-icon="i-mdi-arrow-right"
                                    />
                                </div>
                            </template>

                            <USeparator class="my-2 print:hidden" />

                            <UAccordion class="print:hidden" :items="accordionItems" type="multiple" :unmount-on-hide="false">
                                <template #access>
                                    <UContainer class="mb-4">
                                        <DataNoDataBlock
                                            v-if="
                                                !page.access ||
                                                (page.access?.jobs.length === 0 && page.access?.users.length === 0)
                                            "
                                            icon="i-mdi-file-search"
                                            :message="$t('common.not_found', [$t('common.access', 2)])"
                                        />

                                        <AccessBadges
                                            v-else
                                            :access-level="AccessLevel"
                                            :jobs="page?.access.jobs"
                                            :users="page?.access.users"
                                            i18n-key="enums.wiki"
                                        />
                                    </UContainer>
                                </template>

                                <template v-if="canDo.activity" #activity>
                                    <UContainer class="mb-4">
                                        <List :page-id="page.id" />
                                    </UContainer>
                                </template>

                                <template v-if="canDo.files" #files>
                                    <DataNoDataBlock
                                        v-if="!page.files || page.files.length === 0"
                                        icon="i-mdi-file-search"
                                        :message="$t('common.not_found', [$t('common.file', 2)])"
                                    />
                                    <UContainer v-else class="p-2">
                                        <UPageGrid class="flex-1 sm:grid-cols-1 lg:grid-cols-1 xl:grid-cols-2">
                                            <UPageCard
                                                v-for="file in page.files"
                                                :key="file.id"
                                                :title="file.filePath"
                                                icon="i-mdi-file-document"
                                                orientation="horizontal"
                                                :ui="{ title: 'line-clamp-3! whitespace-normal!' }"
                                            >
                                                <template #default>
                                                    <div class="inline-flex items-center justify-center">
                                                        <GenericImg
                                                            v-if="file.contentType.startsWith('image/')"
                                                            class="h-full max-h-40 w-40"
                                                            :src="file.filePath"
                                                            :alt="file.filePath"
                                                            size="3xl"
                                                        />
                                                        <UIcon
                                                            v-else
                                                            class="h-20 w-20 text-3xl"
                                                            :name="
                                                                file.contentType.startsWith('video/')
                                                                    ? 'i-mdi-video'
                                                                    : 'i-mdi-file-document'
                                                            "
                                                        />
                                                    </div>
                                                </template>

                                                <template #description>
                                                    <ul>
                                                        <li>{{ file.contentType }}</li>
                                                        <li>{{ formatBytes(file.byteSize) }}</li>
                                                    </ul>
                                                </template>
                                            </UPageCard>
                                        </UPageGrid>
                                    </UContainer>
                                </template>
                            </UAccordion>
                        </UPageBody>
                    </template>

                    <template
                        v-if="(page?.meta?.toc === undefined || page?.meta?.toc === true) && tocLinks && tocLinks?.length > 0"
                        #right
                    >
                        <UContentToc
                            class="lg:col-span-2 print:hidden"
                            highlight
                            highlight-variant="circuit"
                            :title="$t('common.toc')"
                            :links="tocLinks"
                            :ui="{ root: 'top-0 lg:px-0 lg:pe-4', container: 'lg:py-4', title: 'font-bold' }"
                        />
                    </template>
                </UPage>
            </UPage>

            <ScrollToTop class="print:hidden" :element="scrollRef?.$el" />
        </template>
    </UDashboardPanel>
</template>
