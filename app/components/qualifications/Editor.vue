<script lang="ts" setup>
import type { UForm } from '#components';
import type { FormSubmitEvent } from '@nuxt/ui';
import type { JSONContent } from '@tiptap/core';
import { z } from 'zod';
import { areExamChoicesUnique } from '~/utils/qualificationExam';
import AccessManager from '~/components/partials/access/AccessManager.vue';
import { enumToAccessLevelEnums, normalizeAccessEntryIds, type AccessType } from '~/components/partials/access/helpers';
import TiptapEditor from '~/components/partials/editor/TiptapEditor.vue';
import RequirementEntry from '~/components/qualifications/RequirementEntry.vue';
import type { HistoryContent } from '~/types/history';
import { contentToEditorValue, tiptapToContent } from '~/utils/content';
import { getQualificationsQualificationsClient } from '~~/gen/ts/clients';
import type { File } from '~~/gen/ts/resources/file/file';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import { ObjectType } from '~~/gen/ts/resources/notifications/clientview/clientview';
import { AccessLevel } from '~~/gen/ts/resources/qualifications/access/access';
import {
    type ExamQuestionSeparator,
    type ExamQuestionYesNo,
    AutoGradeMode,
    QualificationExamMode,
} from '~~/gen/ts/resources/qualifications/exam/exam';
import type {
    Qualification,
    QualificationRequirement,
    QualificationShort,
} from '~~/gen/ts/resources/qualifications/qualifications';
import type { UpdateQualificationRequest, UpdateQualificationResponse } from '~~/gen/ts/services/qualifications/qualifications';
import BackButton from '../partials/BackButton.vue';
import ConfirmModal from '../partials/ConfirmModal.vue';
import DataErrorBlock from '../partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '../partials/data/DataNoDataBlock.vue';
import DataPendingBlock from '../partials/data/DataPendingBlock.vue';
import FormatBuilder from '../partials/FormatBuilder.vue';
import ExamEditor, { examSettingsSchema } from './exam/ExamEditor.vue';
import type { QualificationAccess, UserAccess } from '~~/gen/ts/resources/access/access';

const props = defineProps<{
    qualificationId: number;
}>();

const { t } = useI18n();

const overlay = useOverlay();

const { attr, can, activeChar } = useAuth();

const notifications = useNotificationsStore();

const historyStore = useHistoryStore();

const qualificationsQualificationsClient = await getQualificationsQualificationsClient();
const { resizeAndUpload } = useFileUploader(
    (opts) => qualificationsQualificationsClient.uploadFile(opts),
    'qualifications-exam-questions',
    props.qualificationId,
);
const { uploadImages } = useImageUpload();

const { maxAccessEntries, maxContentLength } = useAppConfig();

const schema = z
    .object({
        weight: z.coerce.number(),
        abbreviation: z.coerce.string().min(3).max(20),
        title: z.coerce.string().min(3).max(255),
        description: z.union([z.string().min(3).max(512), z.string().length(0).optional()]),
        content: z.custom<JSONContent | string>().optional(),
        closed: z.coerce.boolean(),
        draft: z.coerce.boolean(),
        public: z.coerce.boolean(),
        discordSyncEnabled: z.coerce.boolean(),
        discordSettings: z.object({
            roleName: z.string().max(64).optional(),
            roleFormat: z.string().max(64).optional(),
        }),
        examMode: z.enum(QualificationExamMode).default(QualificationExamMode.DISABLED),
        examSettings: examSettingsSchema,
        exam: z.object({
            questions: z
                .object({
                    id: z.coerce.number(),
                    qualificationId: z.coerce.number().default(props.qualificationId),
                    title: z.coerce.string().min(0).max(512),
                    description: z.string().max(1024).optional(),
                    data: z
                        .object({
                            data: z.union([
                                z.object({
                                    oneofKind: z.literal(undefined),
                                }),
                                z.object({
                                    oneofKind: z.literal('separator'),
                                    separator: z.custom<ExamQuestionSeparator>().default({}),
                                }),
                                z.object({
                                    oneofKind: z.literal('image'),
                                    image: z.object({
                                        image: z.custom<File>().optional(),
                                        alt: z.string().max(128).optional(),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('yesno'),
                                    yesno: z.custom<ExamQuestionYesNo>().default({}),
                                }),
                                z.object({
                                    oneofKind: z.literal('freeText'),
                                    freeText: z.object({
                                        minLength: z.coerce.number().nonnegative().max(500000),
                                        maxLength: z.coerce.number().nonnegative().max(500000),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('singleChoice'),
                                    singleChoice: z.object({
                                        choices: z.coerce.string().trim().min(1).max(512).array().min(1).max(10).default([]),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('multipleChoice'),
                                    multipleChoice: z.object({
                                        choices: z.coerce.string().trim().min(1).max(512).array().min(1).max(10).default([]),
                                        limit: z.coerce.number().nonnegative().max(10).default(10).optional(),
                                    }),
                                }),
                            ]),
                        })
                        .default({ data: { oneofKind: undefined } })
                        .optional(),
                    answer: z
                        .object({
                            answerKey: z.coerce.string().max(1024),
                            answer: z.union([
                                z.object({
                                    oneofKind: z.literal(undefined),
                                }),
                                z.object({
                                    oneofKind: z.literal('yesno'),
                                    yesno: z.object({
                                        value: z.coerce.boolean().default(false),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('freeText'),
                                    freeText: z.object({
                                        text: z.coerce.string().max(2048).default(''),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('singleChoice'),
                                    singleChoice: z.object({
                                        choice: z.coerce.string().max(255).default(''),
                                    }),
                                }),
                                z.object({
                                    oneofKind: z.literal('multipleChoice'),
                                    multipleChoice: z.object({
                                        choices: z.coerce.string().max(255).array().max(10).default([]),
                                    }),
                                }),
                            ]),
                        })
                        .default({
                            answerKey: '',
                            answer: { oneofKind: undefined },
                        })
                        .optional(),
                    points: z.coerce.number().min(0).max(99999).optional(),
                    order: z.coerce.number().min(1).max(99999).default(0),
                })
                .array()
                .max(100)
                .default([]),
        }),
        access: z.object({
            jobs: jobsAccessEntries(t).max(maxAccessEntries).default([]),
            users: z.custom<UserAccess>().array().default([]),
            qualifications: z.custom<QualificationAccess>().array().default([]),
        }),
        labelSyncEnabled: z.coerce.boolean(),
        labelSyncFormat: z.string().max(128).optional(),
        files: z.custom<File>().array().max(5).default([]),
        requirements: z.custom<QualificationRequirement>().array().max(10).default([]),
    })
    .superRefine((value, ctx) => {
        const questions = value.exam.questions;
        let autoGradePoints = 0;
        let hasManualQuestion = false;

        questions.forEach((question, index) => {
            const data = question.data?.data;
            if (!data) return;
            if (data.oneofKind === 'freeText') {
                if (data.freeText.maxLength > 0 && data.freeText.minLength > data.freeText.maxLength) {
                    ctx.addIssue({
                        code: 'custom',
                        path: ['exam', 'questions', index, 'data', 'data', 'freeText', 'maxLength'],
                        message: 'zod.custom.qualification_editor.maximum_length_order',
                    });
                }
                hasManualQuestion = true;
                return;
            }
            if (data.oneofKind === 'singleChoice' || data.oneofKind === 'multipleChoice') {
                const choices = data.oneofKind === 'singleChoice' ? data.singleChoice.choices : data.multipleChoice.choices;
                if (!areExamChoicesUnique(choices)) {
                    ctx.addIssue({
                        code: 'custom',
                        path: ['exam', 'questions', index, 'data'],
                        message: 'zod.custom.qualification_editor.choices_unique',
                    });
                }
                if (
                    data.oneofKind === 'multipleChoice' &&
                    data.multipleChoice.limit &&
                    data.multipleChoice.limit > choices.length
                ) {
                    ctx.addIssue({
                        code: 'custom',
                        path: ['exam', 'questions', index, 'data', 'data', 'multipleChoice', 'limit'],
                        message: 'zod.custom.qualification_editor.selection_limit',
                    });
                }
                if (
                    value.examSettings.autoGrade &&
                    data.oneofKind === 'multipleChoice' &&
                    (data.multipleChoice.limit ?? 0) > 0 &&
                    (question.answer?.answer.oneofKind === 'multipleChoice'
                        ? question.answer.answer.multipleChoice.choices.length
                        : 0) > data.multipleChoice.limit!
                ) {
                    // The candidate limit must be at least the number of configured correct choices.
                    ctx.addIssue({
                        code: 'custom',
                        path: ['exam', 'questions', index, 'answer'],
                        message: 'zod.custom.qualification_editor.answer_limit',
                    });
                }
            }
            if (data.oneofKind === 'yesno' || data.oneofKind === 'singleChoice' || data.oneofKind === 'multipleChoice') {
                autoGradePoints += question.points ?? 0;
            }
        });

        if (value.examSettings.autoGrade && hasManualQuestion) {
            ctx.addIssue({
                code: 'custom',
                path: ['examSettings', 'autoGrade'],
                message: 'zod.custom.qualification_editor.manual_grading_required',
            });
        }
        if (value.examSettings.autoGrade && value.examSettings.minimumPoints > autoGradePoints) {
            ctx.addIssue({
                code: 'custom',
                path: ['examSettings', 'minimumPoints'],
                message: 'zod.custom.qualification_editor.minimum_points',
            });
        }
    });

type Schema = z.output<typeof schema>;

const state = reactive<Schema>({
    weight: 0,
    abbreviation: '',
    title: '',
    description: '',
    content: '',
    closed: false,
    draft: false,
    public: false,
    discordSyncEnabled: false,
    discordSettings: {
        roleName: '',
        roleFormat: '',
    },
    examMode: QualificationExamMode.DISABLED,
    examSettings: {
        time: secondsToDuration(360),
        autoGrade: false,
        autoGradeMode: AutoGradeMode.STRICT,
        minimumPoints: 0,
    },
    exam: {
        questions: [],
    },
    access: {
        jobs: [],
        users: [],
        qualifications: [],
    },
    labelSyncEnabled: false,
    labelSyncFormat: '%abbr%: %name%',
    files: [],
    requirements: [],
});

const pendingExamImages = ref(new Map<number, globalThis.File>());
const { hasUnsavedChanges, syncSnapshot } = useSnapshotChanges(state, {
    dirty: computed(() => pendingExamImages.value.size > 0),
});

const saving = ref<boolean>(false);

// Track last saved string and timestamp
let lastSavedString: JSONContent | string | undefined = undefined;
let lastSaveTimestamp = 0;

async function saveHistory(values: Schema, type = 'qualification'): Promise<void> {
    if (saving.value) return;

    const now = Date.now();
    // Skip if identical to last saved or if within MIN_GAP
    if (state.content === lastSavedString || now - lastSaveTimestamp < 5000) return;

    saving.value = true;

    historyStore.addVersion<HistoryContent>(
        type,
        props.qualificationId,
        {
            content: values.content,
            files: values.files,
        },
        `${t('common.qualification', 1)}: ${values.title === '' ? t('common.untitled') : values.title}`,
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

const {
    data: qualification,
    status,
    error,
    refresh,
} = useAuthedLazyAsyncData('userState', `qualification-${props.qualificationId}-editor`, ({ signal }) =>
    getQualification(props.qualificationId, signal),
);

const { sendClientView } = useClientUpdate(ObjectType.QUALIFICATION, () =>
    notifications.add({
        title: { key: 'notifications.qualifications.clientview_update.title', parameters: {} },
        description: { key: 'notifications.qualifications.clientview_update.content', parameters: {} },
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

onBeforeMount(() => sendClientView(props.qualificationId));

async function getQualification(qualificationId: number, signal: AbortSignal): Promise<Qualification> {
    try {
        const call = qualificationsQualificationsClient.getQualification(
            {
                qualificationId: qualificationId,
                withExam: true,
            },
            { abort: signal },
        );
        const { response } = await call;

        return response.qualification!;
    } catch (e) {
        handleGRPCError(e as RpcError);

        if (signal.aborted) throw e;
        await navigateTo('/qualifications');
        throw e;
    }
}

useHead({
    title: () =>
        qualification.value?.title
            ? `${qualification.value.abbreviation}: ${qualification.value.title} - ${t('pages.qualifications.edit.title')}`
            : t('pages.qualifications.edit.title'),
});

function setFromProps(): void {
    if (!qualification.value) return;

    state.abbreviation = qualification.value.abbreviation;
    state.title = qualification.value.title;
    state.description = qualification.value.description;
    state.content = contentToEditorValue(qualification.value.content);
    state.closed = qualification.value.closed;
    state.public = qualification.value.public;
    state.abbreviation = qualification.value.abbreviation;
    state.discordSyncEnabled = qualification.value.discordSyncEnabled;
    state.discordSettings = qualification.value.discordSettings ?? {
        roleName: '',
        roleFormat: '',
    };
    state.examMode =
        qualification.value.examMode === QualificationExamMode.UNSPECIFIED
            ? QualificationExamMode.DISABLED
            : qualification.value.examMode;
    state.examSettings = {
        time: qualification.value.examSettings?.time ?? secondsToDuration(360),
        autoGrade: qualification.value.examSettings?.autoGrade ?? false,
        autoGradeMode:
            qualification.value.examSettings?.autoGradeMode === AutoGradeMode.UNSPECIFIED
                ? AutoGradeMode.STRICT
                : (qualification.value.examSettings?.autoGradeMode ?? AutoGradeMode.STRICT),
        minimumPoints: qualification.value.examSettings?.minimumPoints ?? 0,
    };
    if (qualification.value.exam) {
        qualification.value.exam.questions.forEach((q) => {
            if (!q.data) {
                q.data = { data: { oneofKind: undefined } };
            }

            if (!q.answer)
                q.answer = {
                    answerKey: '',
                    answer: {
                        oneofKind: undefined,
                    },
                };
        });
        state.exam = qualification.value.exam ?? { questions: [] };
    }
    if (qualification.value.access) {
        state.access = { ...qualification.value.access, users: [], qualifications: [] };
    }
    state.labelSyncEnabled = qualification.value.labelSyncEnabled;
    state.labelSyncFormat = qualification.value.labelSyncFormat || '%abbr%: %name%';
    state.files = qualification.value.files;
    state.requirements = qualification.value.requirements;
    pendingExamImages.value = new Map();
    syncSnapshot();
}

watch(qualification, () => setFromProps());

function handleExamImageSelected(file: globalThis.File, questionId: number): void {
    const pending = new Map(pendingExamImages.value);
    pending.set(questionId, file);
    pendingExamImages.value = pending;
}

function handleExamImageCleared(questionId: number): void {
    const pending = new Map(pendingExamImages.value);
    pending.delete(questionId);
    pendingExamImages.value = pending;
}

async function uploadPendingExamImages(values: Schema): Promise<void> {
    if (pendingExamImages.value.size === 0) return;

    for (const [questionId, file] of pendingExamImages.value) {
        const question = values.exam.questions.find((entry) => entry.id === questionId);
        if (!question?.data || question.data.data.oneofKind !== 'image') {
            continue;
        }

        const result = await uploadImages({
            files: [file],
            uploadOne: (selectedFile) => resizeAndUpload(selectedFile),
            invalidTypeNotification: {
                title: {
                    key: 'components.partials.tiptap_editor.notifications.invalid_file_type_images.title',
                    parameters: {},
                },
                description: {
                    key: 'components.partials.tiptap_editor.notifications.invalid_file_type_images.content',
                    parameters: {},
                },
            },
            uploadFailedNotification: () => ({
                title: {
                    key: 'components.partials.tiptap_editor.notifications.image_upload_failed.title',
                    parameters: {},
                },
                description: {
                    key: 'components.partials.tiptap_editor.notifications.image_upload_failed.content',
                    parameters: {},
                },
            }),
        });

        if (!result.ok) {
            throw new Error('Qualification image upload did not return a file');
        }

        const uploadedFile = result.uploaded[0]?.file;
        if (!uploadedFile) {
            notifications.add({
                title: {
                    key: 'components.partials.tiptap_editor.notifications.image_upload_failed.title',
                    parameters: {},
                },
                description: {
                    key: 'components.partials.tiptap_editor.notifications.image_upload_failed.content',
                    parameters: {},
                },
                type: NotificationType.ERROR,
            });
            throw new Error('Qualification image upload did not return a file');
        }

        question.data.data.image.image = uploadedFile;
    }
}

async function updateQualification(values: Schema): Promise<UpdateQualificationResponse> {
    normalizeAccessEntryIds(values.access.jobs);

    const req: UpdateQualificationRequest = {
        qualification: {
            id: props.qualificationId!,
            job: '',
            weight: 0,
            closed: values.closed,
            draft: values.draft,
            public: values.public,
            abbreviation: values.abbreviation,
            title: values.title,
            description: values.description,
            content: tiptapToContent(values.content),
            creatorId: activeChar.value!.userId,
            creatorJob: activeChar.value!.job,
            requirements: state.requirements,
            discordSyncEnabled: values.discordSyncEnabled,
            discordSettings: values.discordSettings,
            examMode: values.examMode,
            examSettings: {
                time: values.examSettings.time,
                autoGrade: values.examSettings.autoGrade,
                autoGradeMode: values.examSettings.autoGradeMode,
                minimumPoints: values.examSettings.minimumPoints,
            },
            exam: {
                questions: values.exam.questions.slice().map((q, idx) => {
                    if (q.answer?.answer.oneofKind === 'singleChoice') {
                        if (q.answer.answer.singleChoice.choice === '__UNDEFINED__') {
                            q.answer.answer.singleChoice.choice = '';
                        }
                    }
                    return {
                        ...q,
                        id: q.id < 0 ? 0 : q.id,
                        order: idx + 1,
                    };
                }),
            },
            access: values.access,
            labelSyncEnabled: values.labelSyncEnabled,
            labelSyncFormat: values.labelSyncFormat,
            files: values.files,
        },
    };

    try {
        const call = qualificationsQualificationsClient.updateQualification(req);
        const { response } = await call;

        notifications.add({
            title: { key: 'notifications.action_successful.title', parameters: {} },
            description: { key: 'notifications.action_successful.content', parameters: {} },
            type: NotificationType.SUCCESS,
        });

        return response;
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

const { submit, isSubmitting, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    if (event.submitter?.getAttribute('role') === 'tab') return;
    await uploadPendingExamImages(event.data);
    await updateQualification(event.data);
    pendingExamImages.value = new Map();
    syncSnapshot();
});

const accessTypes: AccessType[] = [{ label: t('common.job', 2), value: 'job' }];

function updateQualificationRequirement(idx: number, qualification?: QualificationShort): void {
    if (!qualification || !state.requirements[idx]) return;

    state.requirements[idx]!.qualificationId = props.qualificationId ?? 0;
    state.requirements[idx]!.targetQualificationId = qualification.id;
}

const canDo = computed(() => ({
    edit: can('qualifications.QualificationsService/UpdateQualification').value,
    access: true,
    public: attr('qualifications.QualificationsService/UpdateQualification', 'Fields', 'Public').value,
}));

const { invalidContainers, onError } = useFormNavigation(
    schema,
    () => state,
    {
        abbreviation: 'content',
        title: 'content',
        description: 'content',
        content: 'content',
        files: 'content',
        access: 'access',
        exam: 'exam',
        examMode: 'exam',
        examSettings: 'exam',
        closed: 'details',
        public: 'details',
        draft: 'details',
        discordSyncEnabled: 'details',
        discordSettings: 'details',
        labelSyncEnabled: 'details',
        labelSyncFormat: 'details',
        requirements: 'details',
    },
    (tab) => router.push({ query: { ...route.query, tab }, hash: '#control-active-item' }),
);

const items = computed(() => [
    {
        slot: 'content' as const,
        label: invalidContainers.value.has('content')
            ? `${t('common.edit')} (${t('common.form_validation_error')})`
            : t('common.edit'),
        icon: invalidContainers.value.has('content') ? 'i-mdi-alert-circle' : 'i-mdi-pencil',
        value: 'content',
    },
    {
        slot: 'details' as const,
        label: invalidContainers.value.has('details')
            ? `${t('common.detail', 2)} (${t('common.form_validation_error')})`
            : t('common.detail', 2),
        icon: invalidContainers.value.has('details') ? 'i-mdi-alert-circle' : 'i-mdi-details',
        value: 'details',
    },
    {
        slot: 'access' as const,
        label: invalidContainers.value.has('access')
            ? `${t('common.access')} (${t('common.form_validation_error')})`
            : t('common.access'),
        icon: invalidContainers.value.has('access') ? 'i-mdi-alert-circle' : 'i-mdi-key',
        value: 'access',
    },
    {
        slot: 'exam' as const,
        label: invalidContainers.value.has('exam')
            ? `${t('common.exam', 1)} (${t('common.form_validation_error')})`
            : t('common.exam', 1),
        icon: invalidContainers.value.has('exam') ? 'i-mdi-alert-circle' : 'i-mdi-school',
        value: 'exam',
    },
]);

const route = useRoute();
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

const confirmModal = overlay.create(ConfirmModal);

const formRef = useTemplateRef('formRef');
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0 overflow-y-hidden' }">
        <template #header>
            <UDashboardNavbar :title="$t('pages.qualifications.edit.title')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <BackButton :disabled="!canSubmit" />

                    <UButton
                        trailing-icon="i-mdi-content-save"
                        :disabled="!canDo.edit || !canSubmit"
                        :loading="isSubmitting"
                        @click="() => formRef?.submit()"
                    >
                        <span class="hidden truncate sm:block">
                            {{ $t('common.save') }}
                        </span>
                    </UButton>

                    <UButton
                        v-if="qualification?.draft"
                        color="info"
                        trailing-icon="i-mdi-publish"
                        :disabled="!canSubmit"
                        :loading="isSubmitting"
                        @click="
                            confirmModal.open({
                                title: $t('common.publish_confirm.title', { type: $t('common.qualification', 1) }),
                                description: $t('common.publish_confirm.description'),
                                color: 'info',
                                iconClass: 'text-info-500 dark:text-info-400',
                                icon: 'i-mdi-publish',
                                confirm: () => {
                                    state.draft = false;
                                    formRef?.submit();
                                },
                            })
                        "
                    >
                        <span class="hidden truncate sm:block">
                            {{ $t('common.publish') }}
                        </span>
                    </UButton>
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <UForm
                ref="formRef"
                class="flex min-h-0 w-full flex-1 flex-col overflow-y-hidden"
                :schema="schema"
                :state="state"
                @submit="submit"
                @error="onError"
            >
                <DataPendingBlock
                    v-if="isRequestPending(status)"
                    :message="$t('common.loading', [$t('common.qualification', 1)])"
                />
                <DataErrorBlock
                    v-else-if="error"
                    :title="$t('common.unable_to_load', [$t('common.qualification', 1)])"
                    :error="error"
                    :retry="refresh"
                />
                <DataNoDataBlock
                    v-else-if="!qualification"
                    icon="i-mdi-file-search"
                    :message="$t('common.not_found', [$t('common.qualification', 1)])"
                    :retry="refresh"
                />

                <UTabs
                    v-else
                    v-model="selectedTab"
                    class="flex-1 flex-col overflow-y-hidden"
                    :items="items"
                    variant="link"
                    :unmount-on-hide="false"
                    :ui="{ content: 'flex flex-col flex-1 min-h-0 max-h-full overflow-y-hidden' }"
                >
                    <template #content>
                        <div v-if="isRequestPending(status)" class="flex flex-col gap-2">
                            <USkeleton v-for="idx in 6" :key="idx" class="size-24 w-full" />
                        </div>

                        <template v-else>
                            <UDashboardToolbar>
                                <template #default>
                                    <div class="mx-auto my-2 flex w-full max-w-(--breakpoint-xl) flex-col gap-2">
                                        <div class="flex w-full flex-row gap-2">
                                            <UFormField
                                                class="max-w-48 shrink"
                                                name="abbreviation"
                                                :label="$t('common.abbreviation')"
                                                required
                                            >
                                                <UInput
                                                    v-model="state.abbreviation"
                                                    class="w-full"
                                                    name="abbreviation"
                                                    type="text"
                                                    size="xl"
                                                    :placeholder="$t('common.abbreviation')"
                                                    :disabled="!canDo.edit"
                                                />
                                            </UFormField>

                                            <UFormField class="flex-1" name="title" :label="$t('common.title')" required>
                                                <UInput
                                                    v-model="state.title"
                                                    class="w-full"
                                                    name="title"
                                                    type="text"
                                                    size="xl"
                                                    :placeholder="$t('common.title')"
                                                    :disabled="!canDo.edit"
                                                />
                                            </UFormField>
                                        </div>

                                        <div class="flex w-full flex-row gap-2">
                                            <UFormField class="flex-1" name="description" :label="$t('common.description')">
                                                <UTextarea
                                                    v-model="state.description"
                                                    class="w-full"
                                                    name="description"
                                                    block
                                                    :placeholder="$t('common.description')"
                                                    :disabled="!canDo.edit"
                                                />
                                            </UFormField>
                                        </div>
                                    </div>
                                </template>
                            </UDashboardToolbar>

                            <ClientOnly v-if="canDo.edit">
                                <TiptapEditor
                                    v-model="state.content"
                                    v-model:files="state.files"
                                    class="m-2 mx-auto w-full max-w-(--breakpoint-xl) flex-1"
                                    name="content"
                                    :disabled="!canDo.edit"
                                    :saving="saving"
                                    history-type="qualification"
                                    :limit="maxContentLength"
                                    :target-id="props.qualificationId ?? 0"
                                    filestore-namespace="qualifications"
                                    :filestore-service="(opts) => qualificationsQualificationsClient.uploadFile(opts)"
                                />
                            </ClientOnly>
                        </template>
                    </template>

                    <template #access>
                        <UDashboardPanel :ui="{ root: 'min-h-0 overflow-y-auto' }">
                            <template #body>
                                <UContainer>
                                    <UPageCard :title="$t('common.access')">
                                        <AccessManager
                                            v-model:jobs="state.access.jobs"
                                            :target-id="qualificationId ?? 0"
                                            :disabled="!canDo.access"
                                            :access-types="accessTypes"
                                            :access-roles="
                                                enumToAccessLevelEnums(AccessLevel, 'enums.qualifications.AccessLevel')
                                            "
                                            hide-other-jobs
                                            name="access"
                                        />

                                        <UAlert
                                            v-if="
                                                qualification.examMode === QualificationExamMode.REQUEST_NEEDED ||
                                                qualification.examMode === QualificationExamMode.ENABLED
                                            "
                                            class="mt-3"
                                            color="info"
                                            variant="subtle"
                                            icon="i-mdi-information-outline"
                                            :title="$t('components.qualifications.take_access_required.title')"
                                            :description="$t('components.qualifications.take_access_required.description')"
                                        />
                                    </UPageCard>
                                </UContainer>
                            </template>
                        </UDashboardPanel>
                    </template>

                    <template #details>
                        <UDashboardPanel :ui="{ root: 'min-h-0 overflow-y-auto' }">
                            <template #body>
                                <UContainer class="mb-4 flex flex-col gap-4">
                                    <UPageCard :title="$t('common.setting', 2)">
                                        <div class="grid gap-4 md:grid-cols-2">
                                            <UFormField
                                                name="closed"
                                                :label="$t('common.close', 2)"
                                                :description="
                                                    $t('components.qualifications.qualification_editor.closed_description')
                                                "
                                            >
                                                <USwitch v-model="state.closed" :disabled="!canDo.edit" />
                                            </UFormField>

                                            <UFormField
                                                name="public"
                                                :label="$t('common.public')"
                                                :description="
                                                    $t('components.qualifications.qualification_editor.public_description')
                                                "
                                            >
                                                <USwitch v-model="state.public" :disabled="!canDo.public" />
                                            </UFormField>
                                        </div>
                                    </UPageCard>

                                    <UPageCard :title="$t('common.requirements', 2)">
                                        <RequirementEntry
                                            v-for="(requirement, idx) in state.requirements"
                                            :key="requirement.id"
                                            :requirement="requirement"
                                            @update-qualification="updateQualificationRequirement(idx, $event)"
                                            @remove="state.requirements.splice(idx, 1)"
                                        />

                                        <div>
                                            <UTooltip :text="$t('components.qualifications.add_requirement')">
                                                <UButton
                                                    :disabled="!canSubmit"
                                                    icon="i-mdi-plus"
                                                    @click="
                                                        state.requirements.push({
                                                            id: 0,
                                                            qualificationId: 0,
                                                            targetQualificationId: 0,
                                                        })
                                                    "
                                                />
                                            </UTooltip>
                                        </div>
                                    </UPageCard>

                                    <UPageCard :title="$t('common.discord')">
                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordSettings.enabled"
                                            :label="$t('common.enabled')"
                                            :description="
                                                $t('components.qualifications.qualification_editor.discord_enabled_description')
                                            "
                                        >
                                            <USwitch v-model="state.discordSyncEnabled" :disabled="!canDo.edit" />
                                        </UFormField>

                                        <UFormField
                                            name="discordSettings.roleName"
                                            :label="$t('common.role')"
                                            :description="
                                                $t('components.qualifications.qualification_editor.discord_role_description')
                                            "
                                        >
                                            <UInput
                                                v-model="state.discordSettings.roleName"
                                                class="w-full"
                                                name="discordSettings.roleName"
                                                type="text"
                                                :placeholder="$t('common.role')"
                                                :disabled="!canDo.edit"
                                            />
                                        </UFormField>

                                        <UFormField
                                            name="discordSettings.roleFormat"
                                            :label="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.qualifications_role_format.title',
                                                )
                                            "
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.qualifications_role_format.description',
                                                )
                                            "
                                        >
                                            <FormatBuilder
                                                v-model="state.discordSettings.roleFormat!"
                                                :extensions="[
                                                    { label: $t('common.abbreviation'), value: 'abbr' },
                                                    { label: $t('common.name'), value: 'name' },
                                                ]"
                                                :disabled="!canDo.edit"
                                            />
                                        </UFormField>
                                    </UPageCard>

                                    <UPageCard :title="$t('common.label', 1)">
                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="labelSyncEnabled"
                                            :label="$t('common.enabled')"
                                            :description="
                                                $t(
                                                    'components.qualifications.qualification_editor.label_sync_enabled_description',
                                                )
                                            "
                                        >
                                            <USwitch v-model="state.labelSyncEnabled" :disabled="!canDo.edit" />
                                        </UFormField>

                                        <UFormField
                                            name="labelSyncFormat"
                                            :label="
                                                $t('components.qualifications.qualification_editor.label_sync_format.label')
                                            "
                                            :description="
                                                $t(
                                                    'components.qualifications.qualification_editor.label_sync_format.description',
                                                )
                                            "
                                        >
                                            <FormatBuilder
                                                v-model="state.labelSyncFormat!"
                                                :extensions="[
                                                    { label: $t('common.abbreviation'), value: 'abbr' },
                                                    { label: $t('common.name'), value: 'name' },
                                                ]"
                                                :disabled="!canDo.edit"
                                            />
                                        </UFormField>
                                    </UPageCard>
                                </UContainer>
                            </template>
                        </UDashboardPanel>
                    </template>

                    <template #exam>
                        <div v-if="isRequestPending(status)" class="flex flex-col gap-2">
                            <USkeleton v-for="idx in 6" :key="idx" class="size-24 w-full" />
                        </div>

                        <div v-else class="overflow-y-auto">
                            <UContainer class="mb-4 flex flex-col gap-4">
                                <ExamEditor
                                    v-model:exam-mode="state.examMode"
                                    v-model:settings="state.examSettings"
                                    v-model:exam="state.exam"
                                    v-model:files="state.files"
                                    class="mx-auto max-w-(--breakpoint-xl)"
                                    :disabled="!canDo.edit"
                                    :qualification-id="props.qualificationId"
                                    :pending-images="pendingExamImages"
                                    @image-selected="handleExamImageSelected"
                                    @image-cleared="handleExamImageCleared"
                                />
                            </UContainer>
                        </div>
                    </template>
                </UTabs>
            </UForm>
        </template>
    </UDashboardPanel>
</template>
