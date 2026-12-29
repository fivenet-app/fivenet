<script lang="ts" setup>
import type { FormSubmitEvent } from '@nuxt/ui';
import { FileOutlineIcon } from 'mdi-vue3';
import { z } from 'zod';
import SingleHint from '~/components/SingleHint.vue';
import { zWorkflow } from '~/components/documents/templates/types';
import ColorPickerTW from '~/components/partials/ColorPickerTW.vue';
import IconSelectMenu from '~/components/partials/IconSelectMenu.vue';
import SelectMenu from '~/components/partials/SelectMenu.vue';
import AccessManager from '~/components/partials/access/AccessManager.vue';
import { enumToAccessLevelEnums, normalizeAccessEntryIds, type AccessType } from '~/components/partials/access/helpers';
import CategoryBadge from '~/components/partials/documents/CategoryBadge.vue';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '~/components/partials/data/DataPendingBlock.vue';
import TiptapEditor from '~/components/partials/editor/TiptapEditor.vue';
import { TemplateBlock, TemplateBlockEnd } from '~/composables/tiptap/extensions/TemplateBlock';
import { TemplateVar } from '~/composables/tiptap/extensions/TemplateVar';
import { useAuthStore } from '~/stores/auth';
import { CLIPBOARD_MAX_ITEMS } from '~/stores/clipboard';
import { useCompletorStore } from '~/stores/completor';
import { getDocumentsTemplatesClient } from '~~/gen/ts/clients';
import { AccessLevel } from '~~/gen/ts/resources/documents/access/access';
import { ApprovalAssigneeKind, ApprovalRuleKind, OnEditBehavior } from '~~/gen/ts/resources/documents/approval/approval';
import type { Category } from '~~/gen/ts/resources/documents/category/category';
import type { Template, TemplateRequirements } from '~~/gen/ts/resources/documents/templates/templates';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import type { CreateTemplateRequest, UpdateTemplateRequest } from '~~/gen/ts/services/documents/templates';
import PolicyEditor from '../../approval/PolicyEditor.vue';
import ApprovalTasksEditor from './ApprovalTasksEditor.vue';
import SchemaEditor from './SchemaEditor.vue';
import ToolbarButtons from './ToolbarButtons.vue';
import WorkflowEditor from './WorkflowEditor.vue';

const props = defineProps<{
    templateId?: number;
}>();

const { t } = useI18n();

const { game } = useAppConfig();

const authStore = useAuthStore();
const { activeChar } = storeToRefs(authStore);

const notifications = useNotificationsStore();

const completorStore = useCompletorStore();

const { maxAccessEntries } = useAppConfig();

const documentsTemplatesClient = await getDocumentsTemplatesClient();

const schema = z.object({
    title: z.coerce.string().min(3).max(255),
    description: z.coerce.string().max(255),
    color: z.coerce.string().max(7),
    icon: z.string().max(128).optional(),
    contentTitle: z.coerce.string().max(2048),
    content: z.string().optional(),
    contentState: z.union([z.coerce.string().min(1).max(512), z.coerce.string().length(0)]),
    category: z.custom<Category>().optional(),
    jobAccess: jobsAccessEntries(t).max(maxAccessEntries).default([]),
    contentAccess: z.object({
        jobs: jobsAccessEntries(t).max(maxAccessEntries).default([]),
        users: userAccessEntries(t).max(maxAccessEntries).default([]),
        qualifications: qualificationAccessEntries(t).max(0).default([]),
    }),
    workflow: zWorkflow,
    requirements: z.object({
        users: z.object({
            required: z.boolean(),
            min: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
            max: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
        }),
        documents: z.object({
            required: z.boolean(),
            min: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
            max: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
        }),
        vehicles: z.object({
            required: z.boolean(),
            min: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
            max: z.number().min(0).max(CLIPBOARD_MAX_ITEMS),
        }),
    }),
    approval: z
        .object({
            enabled: z.boolean().default(false),

            policy: z.object({
                ruleKind: z.enum(ApprovalRuleKind).default(ApprovalRuleKind.REQUIRE_ALL),
                onEditBehavior: z.enum(OnEditBehavior).default(OnEditBehavior.KEEP_PROGRESS),
                requiredCount: z.number().min(1).max(10).default(2),
                signatureRequired: z.boolean().default(false),
                selfApproveAllowed: z.boolean().default(false),
            }),

            tasks: z
                .union([
                    z.object({
                        ruleKind: z.enum(ApprovalAssigneeKind).default(ApprovalAssigneeKind.JOB_GRADE),
                        userId: z.coerce.number(),
                        job: z.string().optional(),
                        minimumGrade: z.coerce.number().min(game.startJobGrade).optional(),
                        label: z.string().max(120).optional(),
                        signatureRequired: z.coerce.boolean().default(false),
                        slots: z.coerce.number().min(1).max(10).optional().default(1),
                        dueInDays: z.coerce.number().min(1).optional(),
                        comment: z.string().max(255).optional(),
                    }),
                    z.object({
                        ruleKind: z.enum(ApprovalAssigneeKind).default(ApprovalAssigneeKind.JOB_GRADE),
                        userId: z.coerce.number().optional().default(0),
                        job: z.coerce.string(),
                        minimumGrade: z.coerce.number().min(game.startJobGrade),
                        label: z.string().max(120).optional(),
                        signatureRequired: z.coerce.boolean().default(false),
                        slots: z.coerce.number().min(1).max(10).optional().default(1),
                        dueInDays: z.coerce.number().min(1).optional(),
                        comment: z.string().max(255).optional(),
                    }),
                ])
                .array()
                .max(20)
                .default([]),
        })
        .default({
            enabled: false,
            policy: {
                ruleKind: ApprovalRuleKind.REQUIRE_ALL,
                onEditBehavior: OnEditBehavior.KEEP_PROGRESS,
                requiredCount: 2,
                signatureRequired: false,
                selfApproveAllowed: false,
            },
            tasks: [],
        }),
});

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    title: '',
    description: '',
    color: 'primary',
    contentTitle: '',
    content: '',
    contentState: '',
    category: undefined,
    jobAccess: [],
    contentAccess: {
        jobs: [],
        users: [],
        qualifications: [],
    },
    requirements: {
        users: {
            required: false,
            min: 0,
            max: 0,
        },
        documents: {
            required: false,
            min: 0,
            max: 0,
        },
        vehicles: {
            required: false,
            min: 0,
            max: 0,
        },
    },
    workflow: {
        autoClose: {
            autoClose: false,
            autoCloseSettings: {
                message: '',
                duration: 7,
            },
        },

        reminders: {
            reminder: false,
            reminderSettings: {
                reminders: [],
                maxReminderCount: 10,
            },
        },
    },
    approval: {
        enabled: false,
        policy: {
            ruleKind: ApprovalRuleKind.REQUIRE_ALL,
            onEditBehavior: OnEditBehavior.KEEP_PROGRESS,
            requiredCount: 2,
            signatureRequired: false,
            selfApproveAllowed: false,
        },

        tasks: [],
    },
});

const template = ref<Template>();
const loading = ref<boolean>(!!props.templateId);
const loadError = ref<Error>();

const canEdit = computed(() => !props.templateId || (!loading.value && !loadError.value && !!template.value));

const { submit, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    if (event.submitter?.getAttribute('role') === 'tab') return;
    await createOrUpdateTemplate(event.data, props.templateId);
});

const { syncSnapshot } = useSnapshotChanges(state);

const accessTypes: AccessType[] = [{ label: t('common.job', 2), value: 'job' }];
const contentAccessTypes: AccessType[] = [
    { label: t('common.citizen', 2), value: 'user' },
    { label: t('common.job', 2), value: 'job' },
];

type Requirements = Schema['requirements'];

function normalizeRequirements(requirements?: TemplateRequirements): Requirements {
    const specs = (value?: TemplateRequirements['users']): Requirements['users'] => ({
        required: value?.required ?? false,
        min: value?.min ?? 0,
        max: value?.max ?? 0,
    });

    return {
        users: specs(requirements?.users),
        documents: specs(requirements?.documents),
        vehicles: specs(requirements?.vehicles),
    };
}

async function createOrUpdateTemplate(values: Schema, templateId?: number): Promise<void> {
    normalizeAccessEntryIds(values.contentAccess.users);
    normalizeAccessEntryIds(values.contentAccess.jobs);

    normalizeAccessEntryIds(values.jobAccess);

    const req: CreateTemplateRequest | UpdateTemplateRequest = {
        template: {
            id: templateId ?? 0,
            title: values.title,
            description: values.description,
            color: values.color,
            icon: values.icon,
            contentTitle: values.contentTitle,
            // Handle templates as raw HTML content instead of TipTap JSON
            content: values.content ?? '',
            state: values.contentState,
            schema: { requirements: values.requirements },
            contentAccess: values.contentAccess,
            jobAccess: values.jobAccess,
            category: values.category,
            creatorJob: '',
            workflow: {
                reminder: values.workflow.reminders.reminder,
                reminderSettings: {
                    reminders: values.workflow.reminders.reminderSettings.reminders
                        .filter((r) => r.duration !== undefined)
                        .map((r) => ({
                            duration: toDuration((r.duration ? r.duration : 0) * 24 * 60 * 60),
                            message: r.message ?? '',
                        })),
                    maxReminderCount: values.workflow?.reminders.reminderSettings?.maxReminderCount ?? 10,
                },

                autoClose: values.workflow.autoClose.autoClose,
                autoCloseSettings: {
                    duration: toDuration(
                        (values.workflow.autoClose.autoCloseSettings.duration > 0
                            ? values.workflow.autoClose.autoCloseSettings.duration
                            : 1) *
                            24 *
                            60 *
                            60,
                    ),
                    message: values.workflow.autoClose.autoCloseSettings.message ?? '',
                },
            },
            approval: {
                enabled: values.approval.enabled,
                policy: {
                    ruleKind: values.approval.policy.ruleKind,
                    onEditBehavior: values.approval.policy.onEditBehavior,
                    requiredCount: values.approval.policy.requiredCount,
                    signatureRequired: values.approval.policy.signatureRequired,
                    selfApproveAllowed: values.approval.policy.selfApproveAllowed,
                },
                tasks: values.approval.tasks.map((task) => ({
                    ruleKind: task.ruleKind,
                    userId: task.userId,
                    job: task.job ?? '',
                    minimumGrade: task.minimumGrade ?? game.startJobGrade,
                    label: task.label,
                    signatureRequired: task.signatureRequired,
                    slots: task.slots,
                    dueInDays: task.dueInDays,
                    comment: task.comment,
                })),
            },
        },
    };

    try {
        if (templateId === undefined) {
            const call = documentsTemplatesClient.createTemplate(req);
            const { response } = await call;

            notifications.add({
                title: { key: 'notifications.templates.created.title', parameters: {} },
                description: { key: 'notifications.templates.created.title', parameters: {} },
                type: NotificationType.SUCCESS,
            });

            syncSnapshot();

            await navigateTo({
                name: 'documents-templates-id',
                params: { id: response.id },
            });
        } else {
            const call = documentsTemplatesClient.updateTemplate(req);
            const { response } = await call;
            if (response.template) {
                setValuesFromTemplate(response.template);
            }

            notifications.add({
                title: { key: 'notifications.templates.updated.title', parameters: {} },
                description: { key: 'notifications.templates.updated.content', parameters: {} },
                type: NotificationType.SUCCESS,
            });
        }
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

const entriesCategories = ref<Category[]>([]);
const queryCategories = ref('');

watchDebounced(queryCategories, () => findCategories(), {
    debounce: 200,
    maxWait: 1250,
});

async function findCategories(): Promise<void> {
    entriesCategories.value = await completorStore.completeDocumentCategories(queryCategories.value);
}

function setValuesFromTemplate(tpl: Template): void {
    state.title = tpl.title;
    state.description = tpl.description;
    state.color = tpl.color ?? 'primary';
    state.icon = tpl.icon;
    state.contentTitle = tpl.contentTitle;
    state.content = tpl.content;
    state.contentState = tpl.state;
    state.category = tpl.category;
    state.jobAccess = tpl.jobAccess;
    state.contentAccess = {
        jobs: tpl.contentAccess?.jobs ?? [],
        users: tpl.contentAccess?.users ?? [],
        qualifications: [],
    };

    state.requirements = normalizeRequirements(tpl.schema?.requirements);

    const autoCloseDuration = fromDuration(tpl.workflow?.autoCloseSettings?.duration);
    state.workflow = {
        reminders: {
            reminder: tpl.workflow?.reminder ?? false,
            reminderSettings: {
                reminders:
                    tpl.workflow?.reminderSettings?.reminders.map((r) => {
                        const dur = fromDuration(r.duration);
                        return {
                            duration: dur > 0 ? dur / 24 / 60 / 60 : 7,
                            message: r.message ?? '',
                        };
                    }) ?? [],
                maxReminderCount:
                    (tpl.workflow?.reminderSettings?.maxReminderCount ?? 10) <= 0
                        ? 10
                        : (tpl.workflow?.reminderSettings?.maxReminderCount ?? 10),
            },
        },

        autoClose: {
            autoClose: tpl.workflow?.autoClose ?? false,
            autoCloseSettings: {
                message: tpl.workflow?.autoCloseSettings?.message ?? '',
                duration: autoCloseDuration > 0 ? autoCloseDuration / 24 / 60 / 60 : 7,
            },
        },
    };

    state.approval = {
        enabled: tpl.approval?.enabled ?? false,
        policy: {
            ruleKind: tpl.approval?.policy?.ruleKind ?? ApprovalRuleKind.REQUIRE_ALL,
            onEditBehavior: tpl.approval?.policy?.onEditBehavior ?? OnEditBehavior.KEEP_PROGRESS,
            requiredCount: tpl.approval?.policy?.requiredCount ?? 2,
            signatureRequired: tpl.approval?.policy?.signatureRequired ?? false,
            selfApproveAllowed: tpl.approval?.policy?.selfApproveAllowed ?? false,
        },
        tasks:
            tpl.approval?.tasks.map((task) => ({
                ruleKind: task.userId == 0 ? ApprovalAssigneeKind.JOB_GRADE : ApprovalAssigneeKind.USER,
                userId: task.userId,
                job: task.job,
                minimumGrade: task.minimumGrade,
                label: task.label,
                signatureRequired: task.signatureRequired,
                slots: task.slots,
                dueInDays: task.dueInDays,
                comment: task.comment,
            })) ?? [],
    };

    syncSnapshot();
}

const extensions = [TemplateVar.configure(), TemplateBlock.configure(), TemplateBlockEnd.configure()];

async function loadTemplate(): Promise<void> {
    loading.value = true;
    loadError.value = undefined;

    try {
        const call = documentsTemplatesClient.getTemplate({
            templateId: props.templateId!,
            render: false,
        });
        const { response } = await call;
        template.value = response.template;

        if (template.value) {
            setValuesFromTemplate(template.value);
            useHead({
                title: () => `${template.value?.title} - ${t('pages.documents.templates.edit.title')}`,
            });
        }
    } catch (e) {
        loadError.value = e as Error;
        handleGRPCError(e as RpcError);
    } finally {
        loading.value = false;
    }
}

onBeforeMount(async () => {
    if (props.templateId) {
        await loadTemplate();
    } else {
        state.jobAccess.push({
            id: 0,
            targetId: props.templateId ?? 0,
            job: activeChar.value!.job,
            minimumGrade: game.startJobGrade,
            access: activeChar.value!.jobGrade === game.startJobGrade ? AccessLevel.EDIT : AccessLevel.VIEW,
        });
        if (activeChar.value!.jobGrade !== game.startJobGrade) {
            state.jobAccess.push({
                id: 0,
                targetId: 0,
                job: activeChar.value!.job,
                minimumGrade: activeChar.value!.jobGrade,
                access: AccessLevel.EDIT,
            });
        }
    }

    findCategories();
    syncSnapshot();
});

const { invalidContainers, onError } = useFormNavigation(
    schema,
    () => state,
    {
        title: 'details',
        description: 'details',
        color: 'details',
        icon: 'details',
        jobAccess: 'details',
        workflow: 'workflow',
        requirements: 'details',
        approval: 'approval',
        contentTitle: 'content',
        content: 'content',
        contentState: 'content',
        category: 'content',
        contentAccess: 'content',
    },
    (tab) => router.push({ query: { ...route.query, tab }, hash: '#control-active-item' }),
);

const items = computed(() => [
    {
        slot: 'details' as const,
        label: invalidContainers.value.has('details')
            ? `${t('common.detail', 2)} (${t('common.form_validation_error')})`
            : t('common.detail', 2),
        icon: invalidContainers.value.has('details') ? 'i-mdi-alert-circle' : 'i-mdi-details',
        value: 'details',
    },
    {
        slot: 'workflow' as const,
        label: invalidContainers.value.has('workflow')
            ? `${t('common.workflow')} (${t('common.form_validation_error')})`
            : t('common.workflow'),
        icon: invalidContainers.value.has('workflow') ? 'i-mdi-alert-circle' : 'i-mdi-workflow',
        value: 'workflow',
    },
    {
        slot: 'approval' as const,
        label: invalidContainers.value.has('approval')
            ? `${t('common.approvals', 2)} (${t('common.form_validation_error')})`
            : t('common.approvals', 2),
        icon: invalidContainers.value.has('approval') ? 'i-mdi-alert-circle' : 'i-mdi-approval',
        value: 'approval',
    },
    {
        slot: 'content' as const,
        label: invalidContainers.value.has('content')
            ? `${t('common.content')} (${t('common.form_validation_error')})`
            : t('common.content'),
        icon: invalidContainers.value.has('content') ? 'i-mdi-alert-circle' : 'i-mdi-file-edit',
        value: 'content',
    },
]);

const route = useRoute();
const router = useRouter();

const selectedTab = computed({
    get() {
        return (route.query.tab as string) || 'details';
    },
    set(tab) {
        // Hash is specified here to prevent the page from scrolling to the top
        router.push({ query: { tab: tab }, hash: '#control-active-item' });
    },
});

const formRef = useTemplateRef('formRef');
</script>

<template>
    <UDashboardPanel :ui="{ root: 'min-h-0 pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar :title="$t('pages.documents.templates.edit.title')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <PartialsBackButton :to="templateId ? `/documents/templates/${templateId}` : `/documents/templates`" />

                    <UButton
                        trailing-icon="i-mdi-content-save"
                        :disabled="!canSubmit || !canEdit"
                        :loading="!canSubmit || loading"
                        @click="formRef?.submit()"
                    >
                        <span class="hidden truncate sm:block">
                            {{ templateId ? $t('common.save') : $t('common.create') }}
                        </span>
                    </UButton>
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <UForm
                ref="formRef"
                class="mb-4 flex min-h-0 w-full flex-1 flex-col overflow-y-hidden"
                :schema="schema"
                :state="state"
                @submit="submit"
                @error="onError"
            >
                <DataPendingBlock v-if="templateId && loading" :message="$t('common.loading', [$t('common.template', 2)])" />
                <DataErrorBlock
                    v-else-if="templateId && loadError"
                    :title="$t('common.unable_to_load', [$t('common.template', 2)])"
                    :error="loadError"
                    :retry="loadTemplate"
                />
                <DataNoDataBlock v-else-if="templateId && !template" :type="$t('common.template', 2)" :retry="loadTemplate" />

                <UTabs
                    v-else
                    v-model="selectedTab"
                    class="flex-1 flex-col overflow-y-hidden"
                    :items="items"
                    variant="link"
                    :unmount-on-hide="false"
                    :ui="{ list: 'mx-auto', content: 'flex flex-col flex-1 min-h-0 max-h-full overflow-y-auto' }"
                >
                    <template #details>
                        <UContainer class="flex flex-col gap-4 p-4 sm:p-4">
                            <UPageCard :title="$t('common.detail', 2)">
                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="title"
                                    :label="`${$t('common.template')} ${$t('common.title')}`"
                                    required
                                >
                                    <UInput
                                        v-model="state.title"
                                        class="w-full"
                                        name="title"
                                        :placeholder="$t('common.title')"
                                        size="lg"
                                    />
                                </UFormField>

                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="description"
                                    :label="`${$t('common.template')} ${$t('common.description')}`"
                                >
                                    <UTextarea
                                        v-model="state.description"
                                        class="w-full"
                                        name="description"
                                        :rows="4"
                                        :label="$t('common.description')"
                                    />
                                </UFormField>

                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="color"
                                    :label="$t('common.color')"
                                >
                                    <div class="flex flex-1 gap-1">
                                        <ColorPickerTW v-model="state.color" class="flex-1" />
                                    </div>
                                </UFormField>

                                <UFormField class="grid grid-cols-2 items-center gap-2" name="icon" :label="$t('common.icon')">
                                    <div class="flex flex-1 gap-1">
                                        <IconSelectMenu
                                            v-model="state.icon"
                                            class="flex-1"
                                            :color="state.color"
                                            :fallback-icon="FileOutlineIcon"
                                        />

                                        <UButton icon="i-mdi-backspace" @click="state.icon = undefined" />
                                    </div>
                                </UFormField>
                            </UPageCard>

                            <UPageCard :title="`${$t('common.template')} ${$t('common.access')}`">
                                <AccessManager
                                    v-model:jobs="state.jobAccess"
                                    :target-id="templateId ?? 0"
                                    :access-types="accessTypes"
                                    :access-roles="
                                        enumToAccessLevelEnums(AccessLevel, 'enums.documents.AccessLevel').filter(
                                            (e) => e.value === AccessLevel.VIEW || e.value === AccessLevel.EDIT,
                                        )
                                    "
                                    name="jobAccess"
                                    full-name
                                />
                            </UPageCard>

                            <UPageCard :title="$t('common.requirements', 2)">
                                <SchemaEditor v-model="state.requirements" />
                            </UPageCard>
                        </UContainer>
                    </template>

                    <template #workflow>
                        <UContainer class="flex flex-col gap-4 p-4 sm:p-4">
                            <WorkflowEditor v-model="state.workflow" />
                        </UContainer>
                    </template>

                    <template #approval>
                        <UContainer class="flex flex-col gap-4 p-4 sm:p-4">
                            <UPageCard :title="$t('components.documents.approval.policy_form.title', 2)">
                                <UFormField name="approval.enabled" :label="$t('common.enabled')">
                                    <USwitch v-model="state.approval.enabled" />
                                </UFormField>

                                <PolicyEditor v-model="state.approval.policy" :disabled="!state.approval.enabled" />
                            </UPageCard>

                            <UPageCard :title="$t('components.documents.approval.tasks', 2)">
                                <ApprovalTasksEditor
                                    v-model="state.approval.tasks"
                                    :disabled="!state.approval.enabled"
                                    :signature-required="state.approval.policy.signatureRequired"
                                />
                            </UPageCard>
                        </UContainer>
                    </template>

                    <template #content>
                        <UContainer class="flex flex-col gap-4 p-4 sm:p-4">
                            <UPageCard>
                                <UFormField
                                    name="contentTitle"
                                    :label="`${$t('common.content')} ${$t('common.title')}`"
                                    required
                                >
                                    <UTextarea v-model="state.contentTitle" class="w-full" name="contentTitle" :rows="2" />
                                </UFormField>

                                <UFormField name="category" :label="$t('common.category', 1)">
                                    <SelectMenu
                                        v-model="state.category"
                                        class="w-full"
                                        :filter-fields="['name']"
                                        block
                                        nullable
                                        :searchable="
                                            async (q: string) => {
                                                try {
                                                    return await completorStore.completeDocumentCategories(q);
                                                } catch (e) {
                                                    handleGRPCError(e as RpcError);
                                                    throw e;
                                                }
                                            }
                                        "
                                        searchable-key="completor-document-categories"
                                        :search-input="{ placeholder: $t('common.search_field') }"
                                        :ui="{ itemLeadingIcon: 'hidden' }"
                                    >
                                        <template v-if="state.category" #default>
                                            <CategoryBadge :category="state.category" />
                                        </template>

                                        <template #item-label="{ item }">
                                            <CategoryBadge :category="item" />
                                        </template>

                                        <template #empty>
                                            {{ $t('common.not_found', [$t('common.category', 2)]) }}
                                        </template>
                                    </SelectMenu>
                                </UFormField>

                                <UFormField name="contentState" :label="`${$t('common.content')} ${$t('common.state')}`">
                                    <UTextarea v-model="state.contentState" class="w-full" name="contentState" :rows="2" />
                                </UFormField>
                            </UPageCard>

                            <UPageCard :title="`${$t('common.content')} ${$t('common.access')}`">
                                <AccessManager
                                    v-model:jobs="state.contentAccess.jobs"
                                    v-model:users="state.contentAccess.users"
                                    :target-id="templateId ?? 0"
                                    :access-types="contentAccessTypes"
                                    :access-roles="enumToAccessLevelEnums(AccessLevel, 'enums.documents.AccessLevel')"
                                    required-mode="checkbox"
                                    :lock-required-entries="false"
                                    name="contentAccess"
                                />
                            </UPageCard>

                            <UPageCard :title="$t('common.content')">
                                <SingleHint
                                    hint-id="template_editor_templating"
                                    to="https://fivenet.app/user-guides/documents/templates"
                                    external
                                    link-target="_blank"
                                    variant="subtle"
                                />

                                <UFormField
                                    class="flex flex-1 flex-col"
                                    name="content"
                                    :label="`${$t('common.content')} ${$t('common.template')}`"
                                    :ui="{ container: 'flex flex-1 overflow-y-hidden flex-col', error: 'hidden' }"
                                >
                                    <ClientOnly>
                                        <TiptapEditor
                                            v-model="state.content"
                                            class="min-h-120 flex-1 overflow-y-hidden"
                                            content-type="html"
                                            :extensions="extensions"
                                            name="content"
                                            :limit="125_000"
                                            enable-images-job-assets
                                            embedded-image-blocked-context="template"
                                            show-penalty-calculator-button
                                            disable-penalty-calculator-block-editing
                                            enable-penalty-calculator-block-removal
                                        >
                                            <template #toolbar="{ editor }">
                                                <ToolbarButtons :editor="editor" />
                                            </template>
                                        </TiptapEditor>
                                    </ClientOnly>
                                </UFormField>
                            </UPageCard>
                        </UContainer>
                    </template>
                </UTabs>
            </UForm>
        </template>
    </UDashboardPanel>
</template>
