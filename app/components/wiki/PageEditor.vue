<script lang="ts" setup>
import type { UForm } from '#components';
import type { FormSubmitEvent } from '@nuxt/ui';
import type { JSONContent } from '@tiptap/core';
import { z } from 'zod';
import AccessManager from '~/components/partials/access/AccessManager.vue';
import { enumToAccessLevelEnums, normalizeAccessEntryIds } from '~/components/partials/access/helpers';
import TiptapEditor from '~/components/partials/editor/TiptapEditor.vue';
import type { HistoryContent } from '~/types/history';
import { contentToEditorValue, tiptapToContent } from '~/utils/content';
import { getWikiWikiClient } from '~~/gen/ts/clients';
import { ContentType } from '~~/gen/ts/resources/common/content/content';
import type { File } from '~~/gen/ts/resources/file/file';
import { ObjectType } from '~~/gen/ts/resources/notifications/clientview/clientview';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import type { JobAccess, UserAccess } from '~~/gen/ts/resources/access/access';
import { AccessLevel } from '~~/gen/ts/resources/wiki/access/access';
import type { Page, PageShort } from '~~/gen/ts/resources/wiki/page';
import BackButton from '../partials/BackButton.vue';
import ConfirmModal from '../partials/ConfirmModal.vue';
import DataErrorBlock from '../partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '../partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '../partials/data/DataPendingBlock.vue';
import RefreshButton from '../partials/RefreshButton.vue';
import { checkPageAccess, pageToURL } from './helpers';

const props = defineProps<{
    pageId: number;
}>();

const { t } = useI18n();

const overlay = useOverlay();

const { attr, activeChar } = useAuth();

const historyStore = useHistoryStore();

const notifications = useNotificationsStore();

const { maxAccessEntries, maxContentLength } = useAppConfig();

const route = useRoute<'wiki-job-id-slug-edit'>();

function firstRouteParam(value: string | string[] | undefined): string | undefined {
    return Array.isArray(value) ? value[0] : value;
}

function routeSegments(value: string | string[] | undefined): string[] {
    if (Array.isArray(value)) return value;
    return value === undefined ? [] : [value];
}

const logger = useLogger('📃 Wiki');

const wikiClient = await getWikiWikiClient();
const { getPage: getWikiPage, listPages: listWikiPages, updatePage: updateWikiPage } = await useWikiWiki();

const {
    data: page,
    status,
    error,
    refresh,
} = useAuthedLazyAsyncData(
    'userState',
    () => `wiki-page:${route.path}`,
    ({ signal }) => getPage(parseInt(firstRouteParam(route.params.id) ?? '0'), signal),
);

async function getPage(id: number, signal: AbortSignal): Promise<Page | undefined> {
    try {
        return await getWikiPage(id, { abort: signal });
    } catch (e) {
        if (signal.aborted) throw e;

        await navigateTo({
            name: 'wiki-job-id-slug',
            params: {
                job: firstRouteParam(route.params.job) ?? '',
                id: firstRouteParam(route.params.id) ?? '',
                slug: routeSegments(route.params.slug),
            },
        });
        return;
    }
}

useHead({
    title: () =>
        page.value?.meta?.title
            ? `${page.value.meta.title} - ${page.value.jobLabel} - ${t('pages.wiki.edit.title')}`
            : t('pages.wiki.edit.title'),
});

const confirmModal = overlay.create(ConfirmModal);

const { ydoc, provider } = await useCollabDoc('wiki', props.pageId);

const canDo = computed(() => ({
    access: checkPageAccess(page.value?.access, page.value?.meta?.creator, AccessLevel.ACCESS, page.value?.job),
    edit: checkPageAccess(page.value?.access, page.value?.meta?.creator, AccessLevel.EDIT, page.value?.job),
    public: attr('wiki.WikiService/UpdatePage', 'Fields', 'Public').value,
}));

const schema = z.object({
    parentId: z.coerce.number(),
    meta: z.object({
        title: z.coerce.string().min(3).max(255),
        description: z.coerce.string().max(512),
        toc: z.coerce.boolean(),
        draft: z.coerce.boolean(),
        public: z.coerce.boolean(),
        startpage: z.coerce.boolean(),
    }),
    content: z.custom<JSONContent | string>().optional(),
    access: z.object({
        jobs: jobsAccessEntries(t).max(maxAccessEntries).default([]),
        users: userAccessEntries(t).max(maxAccessEntries).default([]),
        qualifications: qualificationAccessEntries(t).max(0).default([]),
    }),
    files: z.custom<File>().array().max(5).default([]),
});

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    parentId: 0,
    meta: {
        title: '',
        description: '',
        toc: true,
        draft: true,
        public: false,
        startpage: false,
    },
    content: '',
    access: {
        jobs: [],
        users: [],
        qualifications: [],
    },
    files: [],
});

const {
    data: pages,
    refresh: pagesRefresh,
    status: pagesStatus,
} = useAuthedLazyAsyncData(
    'userState',
    () => `wiki-pages-id:${props.pageId}-editor`,
    async ({ signal }) => {
        const job = firstRouteParam(route.params.job) ?? activeChar.value?.job ?? '';
        const response = await listWikiPages(
            {
                pagination: {
                    offset: 0,
                },
                job: job,
                rootOnly: false,
            },
            { abort: signal },
        );

        return response.pages;
    },
    {
        default: () => [] as PageShort[],
    },
);

const { hasUnsavedChanges, syncSnapshot } = useSnapshotChanges(state);
const saving = ref<boolean>(false);

// Track last saved string and timestamp
let lastSavedString: JSONContent | string | undefined = undefined;
let lastSaveTimestamp = 0;

async function saveHistory(values: Schema, type = 'wiki'): Promise<void> {
    if (saving.value) return;

    const now = Date.now();
    // Skip if identical to last saved or if within MIN_GAP
    if (state.content === lastSavedString || now - lastSaveTimestamp < 5000) return;

    saving.value = true;

    historyStore.addVersion<HistoryContent>(
        type,
        props.pageId,
        {
            content: values.content,
            files: values.files,
        },
        `${t('common.wiki')}: ${values.meta.title === '' ? t('common.untitled') : values.meta.title}`,
    );

    useTimeoutFn(() => {
        saving.value = false;
    }, 1750);

    lastSavedString = state.content;
    lastSaveTimestamp = now;
}

historyStore.handleRefresh(() => saveHistory(state));

watchDebounced(
    state,
    () => {
        if (hasUnsavedChanges.value) {
            saveHistory(state);
        }
    },
    {
        debounce: 1000,
        maxWait: 2500,
    },
);

function setFromProps(): void {
    if (!page.value) return;

    const input = JSON.parse(JSON.stringify(page.value)) as Page;

    state.parentId = input?.parentId ?? 0;
    state.meta.title = input.meta?.title ?? '';
    state.meta.description = input.meta?.description ?? '';
    state.content = contentToEditorValue(input.content);
    state.meta.toc = input.meta?.toc ?? true;
    state.meta.draft = input.meta?.draft ?? true;
    state.meta.public = input.meta?.public ?? false;
    state.meta.startpage = input.meta?.startpage ?? false;
    state.access = input.access ? structuredClone(toRaw(input.access)) : { jobs: [], qualifications: [], users: [] };
    state.files = input.files;

    syncSnapshot();
}

const onSync = (s: boolean) => {
    if (!s) return;

    if (ydoc.getXmlFragment('content').length === 0) {
        logger.info('PageEditor - Content is empty, setting from props');
        // If the content is empty, we need to set it from the props
        setFromProps();
    }

    syncSnapshot();
    provider.off('sync', onSync);
};
provider.on('sync', onSync);

async function updatePage(values: Schema): Promise<void> {
    normalizeAccessEntryIds(values.access.users);
    values.access.users.forEach((user) => {
        user.user = undefined; // Clear user object to avoid sending unnecessary data
    });
    normalizeAccessEntryIds(values.access.jobs);

    const req: Page = {
        id: page.value?.id ?? 0,
        job: page.value?.job ?? '',
        meta: {
            title: values.meta.title,
            description: values.meta.description,
            contentType: ContentType.HTML,
            public: values.meta.public,
            toc: values.meta.toc,
            draft: values.meta.draft,
            startpage: values.meta.startpage,
            tags: [],
        },
        content: tiptapToContent(values.content),
        parentId: values.parentId,
        access: values.access,
        files: values.files,
    };

    const responsePage = await updateWikiPage(req);

    notifications.add({
        title: { key: 'notifications.action_successful.title', parameters: {} },
        description: { key: 'notifications.action_successful.content', parameters: {} },
        type: NotificationType.SUCCESS,
    });

    if (responsePage) {
        page.value = responsePage;
    }

    syncSnapshot();
}

type PageItem = { id: number; title: string; draft: boolean };

function pageChildrenToList(p: PageShort, prefix?: string): PageItem[] {
    const list = [];

    const title = p.title === '' ? t('common.untitled') : p.title;
    list.push({
        id: p.id,
        title: (prefix !== undefined ? `${prefix} > ` : '') + title,
        draft: p.draft,
    });
    if (p.children.length > 0) {
        p.children.filter((c) => c.id !== p.id).forEach((c) => list.push(...pageChildrenToList(c, title)));
    }

    return list;
}

const parentPages = computedAsync(() => {
    const pagesList = pages.value
        .flatMap((p) => pageChildrenToList(p))
        .filter((p) => !page.value?.id || p.id !== page.value?.id)
        .sort((a, b) => {
            const aDraft = a?.draft ?? false;
            const bDraft = b?.draft ?? false;

            if (aDraft !== bDraft) {
                // Drafts go last
                return aDraft ? 1 : -1;
            }
            return a.title.localeCompare(b.title);
        });

    if (page.value?.parentId && pagesList.find((p) => p.id === page.value?.parentId) === undefined) {
        pagesList.unshift({
            id: page.value.parentId,
            title: `${t('common.parent_page')} - ${t('common.id')}: ${page.value.parentId}`,
            draft: page.value.meta?.draft ?? false,
        });
    }

    pagesList.unshift({
        id: 0,
        title: t('common.none_selected', [t('common.parent_page')]),
        draft: false,
    });

    return pagesList;
});

const mayLoseAccess = computed(
    () =>
        !!page.value &&
        checkPageAccess(page.value.access, page.value.meta?.creator, AccessLevel.VIEW, page.value.job) &&
        !checkPageAccess(state.access, page.value.meta?.creator, AccessLevel.VIEW, page.value.job),
);

const { invalidContainers, onError } = useFormNavigation(
    schema,
    () => state,
    { parentId: 'details', meta: 'details', content: 'content', files: 'content', access: 'access' },
    (tab) => router.push({ query: { ...route.query, tab }, hash: '#control-active-item' }),
);

const items = computed(() => [
    {
        slot: 'details' as const,
        label: invalidContainers.value.has('details')
            ? `${t('common.details')} (${t('common.form_validation_error')})`
            : t('common.details'),
        icon: invalidContainers.value.has('details') ? 'i-mdi-alert-circle' : 'i-mdi-information-outline',
        value: 'details',
    },
    {
        slot: 'content' as const,
        label: invalidContainers.value.has('content')
            ? `${t('common.content')} (${t('common.form_validation_error')})`
            : t('common.content'),
        icon: invalidContainers.value.has('content') ? 'i-mdi-alert-circle' : 'i-mdi-pencil',
        value: 'content',
    },
    {
        slot: 'access' as const,
        label: invalidContainers.value.has('access')
            ? `${t('common.access')} (${t('common.form_validation_error')})`
            : mayLoseAccess.value
              ? `${t('common.access')} (${t('components.documents.access_loss.title')})`
              : t('common.access'),
        icon: invalidContainers.value.has('access') ? 'i-mdi-alert-circle' : mayLoseAccess.value ? 'i-mdi-alert' : 'i-mdi-key',
        value: 'access',
    },
]);

const router = useRouter();

const selectedTab = computed({
    get() {
        return (route.query.tab as string) || 'content';
    },
    set(tab) {
        // Hash is specified here to prevent the page from scrolling to the top
        router.push({ query: { tab: tab }, hash: '#control-active-item' });
    },
});

// Handle the client update event
const { sendClientView } = useClientUpdate(ObjectType.WIKI_PAGE, () =>
    notifications.add({
        title: { key: 'notifications.wiki.clientview_update.title', parameters: {} },
        description: { key: 'notifications.wiki.clientview_update.content', parameters: {} },
        duration: 7500,
        type: NotificationType.INFO,
        actions: [
            {
                label: { key: 'common.refresh', parameters: {} },
                icon: 'i-mdi-refresh',
                onClick: () => refresh(),
            },
        ],
    }),
);
onBeforeMount(() => {
    if (props.pageId > 0) sendClientView(props.pageId);
});

const { submit, isSubmitting, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    if (event.submitter?.getAttribute('role') === 'tab') return;
    if (mayLoseAccess.value) {
        await router.push({ query: { ...route.query, tab: 'access' }, hash: '#control-active-item' });
        confirmModal.open({
            title: t('components.documents.access_loss.title'),
            description: t('components.documents.access_loss.description'),
            color: 'warning',
            icon: 'i-mdi-alert',
            iconClass: 'text-amber-500',
            confirm: () => updatePage(event.data),
        });
        return;
    }
    await updatePage(event.data);
});

useYText(ydoc.getText('title'), toRef(state.meta, 'title'), { provider: provider });
useYText(ydoc.getText('description'), toRef(state.meta, 'description'), { provider: provider });
const detailsYdoc = ydoc.getMap('details');
useYNumber(detailsYdoc, 'parentId', toRef(state, 'parentId'), { provider: provider });
useYBoolean(detailsYdoc, 'public', toRef(state.meta, 'public'), { provider: provider });
useYBoolean(detailsYdoc, 'toc', toRef(state.meta, 'toc'), { provider: provider });
useYBoolean(detailsYdoc, 'draft', toRef(state.meta, 'draft'), { provider: provider });

// Access
useYArrayFiltered<JobAccess>(
    ydoc.getArray('access_jobs'),
    toRef(state.access, 'jobs'),
    { omit: ['createdAt', 'user'], nested: false },
    { provider: provider },
);
useYArrayFiltered<UserAccess>(
    ydoc.getArray('access_users'),
    toRef(state.access, 'users'),
    {
        omit: ['createdAt', 'user'],
        nested: false,
    },
    { provider: provider },
);

// Files
useYArrayFiltered<File>(
    ydoc.getArray('files'),
    toRef(state, 'files'),
    {
        omit: ['createdAt', 'meta'],
    },
    { provider: provider },
);

provide('yjsDoc', ydoc);
provide('yjsProvider', provider);

const formRef = useTemplateRef('formRef');
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar :title="$t('common.wiki')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <BackButton :disabled="!canSubmit" />

                    <UButton
                        v-if="page"
                        trailing-icon="i-mdi-content-save"
                        :disabled="!canSubmit"
                        :label="$t('common.save')"
                        :ui="{ label: 'hidden truncate sm:block' }"
                        @click="formRef?.submit()"
                    />

                    <UButton
                        v-if="canDo.edit && page?.meta?.draft"
                        color="info"
                        trailing-icon="i-mdi-publish"
                        :disabled="!canSubmit"
                        :loading="isSubmitting"
                        :label="$t('common.publish')"
                        :ui="{ label: 'hidden truncate sm:block' }"
                        @click="
                            confirmModal.open({
                                title: $t('common.publish_confirm.title', { type: $t('common.document', 1) }),
                                description: $t('common.publish_confirm.description'),
                                color: 'info',
                                iconClass: 'text-info-500 dark:text-info-400',
                                icon: 'i-mdi-publish',
                                confirm: () => {
                                    state.meta.draft = false;
                                    formRef?.submit();
                                },
                            })
                        "
                    />
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <UForm
                ref="formRef"
                class="flex min-h-full w-full max-w-full flex-1 flex-col overflow-y-auto"
                :schema="schema"
                :state="state"
                @submit="submit"
                @error="onError"
            >
                <DataPendingBlock v-if="isRequestPending(status)" :message="$t('common.loading', [$t('common.page', 1)])" />
                <DataErrorBlock
                    v-else-if="error"
                    :title="$t('common.unable_to_load', [$t('common.page', 1)])"
                    :error="error"
                    :retry="refresh"
                />
                <DataNoDataBlock
                    v-else-if="!page"
                    icon="i-mdi-file-search"
                    :message="$t('common.not_found', [$t('common.page', 1)])"
                />

                <UTabs
                    v-else
                    v-model="selectedTab"
                    class="flex flex-1 flex-col"
                    :items="items"
                    variant="link"
                    :unmount-on-hide="false"
                    :ui="{ content: 'h-full' }"
                >
                    <template #details>
                        <UDashboardPanel :ui="{ root: 'h-full min-h-0', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
                            <template #body>
                                <div class="mx-auto flex w-full max-w-(--breakpoint-xl) flex-col gap-4 overflow-y-auto p-4">
                                    <UFormField
                                        class="flex-1"
                                        name="meta.parentId"
                                        :label="$t('common.parent_page')"
                                        :description="$t('components.wiki.PageEditor.parent_page_description')"
                                    >
                                        <div class="flex items-center gap-1">
                                            <ClientOnly>
                                                <USelectMenu
                                                    v-model="state.parentId"
                                                    class="flex-1"
                                                    value-key="id"
                                                    label-key="title"
                                                    :disabled="!canDo.edit"
                                                    :items="parentPages"
                                                >
                                                    <template #default>
                                                        {{
                                                            state.parentId
                                                                ? (parentPages?.find((p) => p.id === state.parentId)?.title ??
                                                                  $t('common.na'))
                                                                : $t('common.none_selected', [$t('common.parent_page')])
                                                        }}
                                                    </template>

                                                    <template #empty>
                                                        {{ $t('common.not_found', [$t('common.page', 2)]) }}
                                                    </template>
                                                </USelectMenu>
                                            </ClientOnly>

                                            <RefreshButton
                                                class="mt-1 -ml-2"
                                                :loading="isRequestPending(pagesStatus)"
                                                icon-only
                                                @click="() => pagesRefresh()"
                                            />
                                        </div>
                                    </UFormField>

                                    <UFormField name="meta.title" :label="$t('common.title')">
                                        <UInput v-model="state.meta.title" class="w-full" size="xl" :disabled="!canDo.edit" />
                                    </UFormField>

                                    <UFormField name="meta.description" :label="$t('common.description')">
                                        <UTextarea
                                            v-model="state.meta.description"
                                            class="w-full"
                                            :rows="2"
                                            :disabled="!canDo.edit"
                                        />
                                    </UFormField>

                                    <div class="grid gap-4 md:grid-cols-2">
                                        <UPageCard v-if="canDo.public">
                                            <UFormField
                                                class="md:flex md:items-center md:gap-4"
                                                name="meta.public"
                                                :label="$t('common.public')"
                                                :description="$t('components.wiki.PageEditor.public_description')"
                                                :ui="{ wrapper: 'flex-1' }"
                                            >
                                                <USwitch v-model="state.meta.public" :disabled="!canDo.edit || !canDo.public" />
                                            </UFormField>
                                        </UPageCard>

                                        <UPageCard>
                                            <UFormField
                                                class="md:flex md:items-center md:gap-4"
                                                name="meta.startpage"
                                                :label="$t('common.startpage')"
                                                :description="$t('components.wiki.PageEditor.startpage_description')"
                                                :ui="{ wrapper: 'flex-1' }"
                                            >
                                                <USwitch
                                                    v-model="state.meta.startpage"
                                                    :disabled="!canDo.edit || !canDo.public"
                                                />
                                            </UFormField>
                                        </UPageCard>

                                        <UPageCard>
                                            <UFormField
                                                class="md:flex md:items-center md:gap-4"
                                                name="meta.toc"
                                                :label="$t('common.toc', 2)"
                                                :description="$t('components.wiki.PageEditor.toc_description')"
                                                :ui="{ wrapper: 'flex-1' }"
                                            >
                                                <USwitch v-model="state.meta.toc" :disabled="!canDo.edit" />
                                            </UFormField>
                                        </UPageCard>
                                    </div>
                                </div>
                            </template>
                        </UDashboardPanel>
                    </template>

                    <template #content>
                        <UDashboardPanel :ui="{ root: 'h-full min-h-0', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
                            <template #body>
                                <ClientOnly>
                                    <TiptapEditor
                                        v-model="state.content"
                                        v-model:files="state.files"
                                        class="mx-auto mb-2 h-full w-full max-w-(--breakpoint-xl) flex-1 overflow-y-hidden"
                                        name="content"
                                        :limit="maxContentLength"
                                        :disabled="!canDo.edit"
                                        history-type="wiki"
                                        :saving="saving"
                                        enable-collab
                                        :target-id="page?.id"
                                        filestore-namespace="wiki"
                                        :filestore-service="(opts) => wikiClient.uploadFile(opts)"
                                    >
                                        <template #linkModal="{ state: linkState }">
                                            <USeparator class="mt-1" :label="$t('common.or')" orientation="horizontal" />

                                            <UFormField
                                                class="w-full"
                                                name="url"
                                                :label="`${$t('common.wiki')} ${$t('common.page')}`"
                                            >
                                                <ClientOnly>
                                                    <USelectMenu
                                                        label-key="title"
                                                        :items="pages"
                                                        @update:model-value="
                                                            ($event) => (linkState.url = pageToURL($event, true))
                                                        "
                                                    >
                                                        <template #empty>
                                                            {{ $t('common.not_found', [$t('common.page', 2)]) }}
                                                        </template>
                                                    </USelectMenu>
                                                </ClientOnly>
                                            </UFormField>
                                        </template>
                                    </TiptapEditor>
                                </ClientOnly>
                            </template>
                        </UDashboardPanel>
                    </template>

                    <template #access>
                        <UDashboardPanel :ui="{ root: 'min-h-0' }">
                            <template #body>
                                <div class="mx-auto w-full max-w-(--breakpoint-xl)">
                                    <UPageCard :title="$t('common.access')">
                                        <UFormField name="access">
                                            <AccessManager
                                                v-model:jobs="state.access.jobs"
                                                v-model:users="state.access.users"
                                                :disabled="!canDo.access"
                                                :target-id="page.id ?? 0"
                                                :access-roles="enumToAccessLevelEnums(AccessLevel, 'enums.wiki.AccessLevel')"
                                                name="access"
                                            />
                                        </UFormField>
                                    </UPageCard>
                                </div>
                            </template>
                        </UDashboardPanel>
                    </template>
                </UTabs>
            </UForm>
        </template>
    </UDashboardPanel>
</template>
