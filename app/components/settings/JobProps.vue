<script lang="ts" setup>
import { LazyPartialsCodeDiff } from '#components';
import type { FormSubmitEvent } from '@nuxt/ui';
import { vMaska } from 'maska/vue';
import { z } from 'zod';
import ColorPicker from '~/components/partials/ColorPicker.vue';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import DataNoDataBlock from '~/components/partials/data/DataNoDataBlock.vue';
import GenericTime from '~/components/partials/elements/GenericTime.vue';
import StreamerModeAlert from '~/components/partials/StreamerModeAlert.vue';
import { useAuthStore } from '~/stores/auth';
import { useSettingsStore } from '~/stores/settings';
import { getSettingsSettingsClient } from '~~/gen/ts/clients';
import type { Guild } from '~~/gen/ts/resources/discord/discord';
import { JobProps } from '~~/gen/ts/resources/jobs/props/props';
import { type DiscordSyncChange, UserInfoSyncUnemployedMode } from '~~/gen/ts/resources/jobs/settings/settings';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import ConfirmModal from '../partials/ConfirmModal.vue';
import GenericImg from '../partials/elements/GenericImg.vue';
import FormatBuilder from '../partials/FormatBuilder.vue';
import NotSupportedTabletBlock from '../partials/NotSupportedTabletBlock.vue';
import SelectMenu from '../partials/SelectMenu.vue';
import { removeJobLogo } from './jobPropsLogo';

const props = withDefaults(defineProps<{ discord?: boolean }>(), { discord: false });

const overlay = useOverlay();

const { can } = useAuth();

const settingsStore = useSettingsStore();
const { streamerMode, nuiEnabled } = storeToRefs(settingsStore);

const appConfig = useAppConfig();

const authStore = useAuthStore();
const { jobProps: authJobProps } = storeToRefs(authStore);

const notifications = useNotificationsStore();

const settingsSettingsClient = await getSettingsSettingsClient();

const fullSchema = z.object({
    livemapMarkerColor: z.coerce.string().length(7),
    quickButtons: z.object({
        penaltyCalculator: z.coerce.boolean(),
    }),
    radioFrequency: z.coerce.string().max(24),
    discordGuildId: z.coerce.string().max(48),
    discordSyncSettings: z.object({
        dryRun: z.coerce.boolean(),
        userInfoSync: z.coerce.boolean(),
        userInfoSyncSettings: z.object({
            employeeRoleEnabled: z.coerce.boolean(),
            employeeRoleFormat: z.coerce.string().max(64),
            gradeRoleFormat: z.coerce.string().max(64),
            unemployedEnabled: z.coerce.boolean(),
            unemployedMode: z.enum(UserInfoSyncUnemployedMode),
            unemployedRoleName: z.coerce.string().max(64),
            syncNicknames: z.coerce.boolean(),
            groupMapping: z
                .object({
                    name: z.coerce.string().max(64),
                    fromGrade: z.coerce.number().min(appConfig.game.startJobGrade).max(99999),
                    toGrade: z.coerce.number().min(appConfig.game.startJobGrade).max(99999),
                })
                .array()
                .max(25)
                .default([]),
        }),
        statusLog: z.coerce.boolean(),
        statusLogSettings: z.object({
            channelId: z.coerce.string().max(64),
        }),
        jobsAbsence: z.coerce.boolean(),
        jobsAbsenceSettings: z.object({
            absenceRole: z.coerce.string().max(64),
        }),
        groupSyncSettings: z.object({
            ignoredRoleIds: z.coerce.string().max(64).array().max(20).default([]),
        }),
        qualificationsRoleFormat: z.coerce.string().max(64),
    }),
    settings: z.object({
        absencePastDays: z.coerce.number().int().nonnegative().min(0).max(31),
        absenceFutureDays: z.coerce.number().int().nonnegative().min(0).max(186),
    }),
});

const schema = props.discord
    ? fullSchema.pick({ discordGuildId: true, discordSyncSettings: true })
    : fullSchema.omit({ discordGuildId: true, discordSyncSettings: true });

type Schema = z.output<typeof fullSchema>;

const state = reactive<Schema>({
    livemapMarkerColor: '',
    quickButtons: {
        penaltyCalculator: false,
    },
    radioFrequency: '',
    discordGuildId: '',
    discordSyncSettings: {
        dryRun: true,
        userInfoSync: false,
        userInfoSyncSettings: {
            employeeRoleEnabled: false,
            employeeRoleFormat: '',
            gradeRoleFormat: '',
            unemployedEnabled: false,
            unemployedMode: UserInfoSyncUnemployedMode.GIVE_ROLE,
            unemployedRoleName: '',
            syncNicknames: true,
            groupMapping: [],
        },
        statusLog: false,
        statusLogSettings: {
            channelId: '',
        },
        jobsAbsence: false,
        jobsAbsenceSettings: {
            absenceRole: '',
        },
        groupSyncSettings: {
            ignoredRoleIds: [],
        },
        qualificationsRoleFormat: '',
    },
    settings: {
        absencePastDays: 7,
        absenceFutureDays: 93,
    },
});

const pendingJobLogo = ref<File | undefined>();
const logoCacheBuster = ref(0);
const isDeletingJobLogo = ref(false);
const { hasUnsavedChanges, syncSnapshot } = useSnapshotChanges(
    computed(() =>
        props.discord
            ? { discordGuildId: state.discordGuildId, discordSyncSettings: state.discordSyncSettings }
            : {
                  livemapMarkerColor: state.livemapMarkerColor,
                  quickButtons: state.quickButtons,
                  radioFrequency: state.radioFrequency,
                  settings: state.settings,
              },
    ),
    {
        dirty: computed(() => pendingJobLogo.value !== undefined),
    },
);

async function getJobProps(signal: AbortSignal): Promise<JobProps> {
    try {
        if (props.discord) {
            const { response } = await settingsSettingsClient.getJobDiscordSettings({}, { abort: signal });
            return JobProps.create({ job: authJobProps.value?.job ?? '', ...response });
        }
        const { response } = await settingsSettingsClient.getJobProps({}, { abort: signal });
        return response.jobProps!;
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

const {
    data: jobProps,
    status,
    refresh,
    error,
} = useAuthedLazyAsyncData(
    'capabilities',
    props.discord ? 'settings-job-discord' : 'settings-jobprops',
    ({ signal }) => getJobProps(signal),
    { enabled: computed(() => !props.discord || appConfig.discord.botEnabled) },
);

async function setJobProps(values: Schema): Promise<void> {
    if (!jobProps.value) return;

    if (props.discord) {
        try {
            const { response } = await settingsSettingsClient.setJobDiscordSettings({
                discordGuildId: values.discordGuildId.trim() || undefined,
                discordSyncSettings: values.discordSyncSettings,
            });
            if (response.jobProps) {
                jobProps.value = response.jobProps;
                authStore.setJobProps(response.jobProps);
                setSettingsValues();
                hasRemoteJobPropsChange.value = false;
            }
            notifications.add({
                title: { key: 'notifications.settings.job_props.title', parameters: {} },
                description: { key: 'notifications.settings.job_props.content', parameters: {} },
                type: NotificationType.SUCCESS,
            });
        } catch (e) {
            handleGRPCError(e as RpcError);
            throw e;
        }
        return;
    }

    if (pendingJobLogo.value) {
        const file = pendingJobLogo.value;
        const result = await uploadImages({
            files: [file],
            uploadOne: (f) => resizeAndUpload(f),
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
            throw new Error('Job logo upload did not return a file');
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
            throw new Error('Job logo upload did not return a file');
        }

        jobProps.value.logoFile = uploadedFile;
        jobProps.value.logoFileId = uploadedFile.id;
    }

    jobProps.value.livemapMarkerColor = values.livemapMarkerColor;
    jobProps.value.quickButtons = values.quickButtons;
    jobProps.value.radioFrequency = values.radioFrequency;
    if (!jobProps.value.settings) {
        jobProps.value.settings = {
            absencePastDays: 7,
            absenceFutureDays: 93,
        };
    }
    jobProps.value.settings.absencePastDays = values.settings.absencePastDays;
    jobProps.value.settings.absenceFutureDays = values.settings.absenceFutureDays;

    try {
        const { response } = await settingsSettingsClient.setJobProps({
            jobProps: JobProps.create({
                job: jobProps.value.job,
                livemapMarkerColor: values.livemapMarkerColor,
                quickButtons: values.quickButtons,
                radioFrequency: values.radioFrequency,
                logoFileId: jobProps.value.logoFileId,
                settings: jobProps.value.settings,
            }),
        });

        notifications.add({
            title: { key: 'notifications.settings.job_props.title', parameters: {} },
            description: { key: 'notifications.settings.job_props.content', parameters: {} },
            type: NotificationType.SUCCESS,
        });

        if (response.jobProps) {
            jobProps.value = response.jobProps;
            authStore.setJobProps(jobProps.value);
            setSettingsValues();
            pendingJobLogo.value = undefined;
            hasRemoteJobPropsChange.value = false;
        }
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

function setSettingsValues(): void {
    if (!jobProps.value) return;

    const current = JobProps.clone(jobProps.value);

    if (current.livemapMarkerColor) {
        state.livemapMarkerColor = current.livemapMarkerColor;
    }
    if (current.quickButtons) {
        state.quickButtons = current.quickButtons;
    }
    state.radioFrequency = current.radioFrequency ?? '';
    state.discordGuildId = current.discordGuildId ?? '';
    if (current.discordSyncSettings) {
        state.discordSyncSettings.dryRun = current.discordSyncSettings.dryRun;
        state.discordSyncSettings.statusLog = current.discordSyncSettings.statusLog;
        if (current.discordSyncSettings.statusLogSettings) {
            state.discordSyncSettings.statusLogSettings = current.discordSyncSettings.statusLogSettings;
        }
        state.discordSyncSettings.userInfoSync = current.discordSyncSettings.userInfoSync;
        if (current.discordSyncSettings.userInfoSyncSettings) {
            state.discordSyncSettings.userInfoSyncSettings = current.discordSyncSettings.userInfoSyncSettings;

            state.discordSyncSettings.userInfoSyncSettings.employeeRoleFormat =
                state.discordSyncSettings.userInfoSyncSettings.employeeRoleFormat.replaceAll('%s', '%job%');
        }
        state.discordSyncSettings.jobsAbsence = current.discordSyncSettings.jobsAbsence;
        if (current.discordSyncSettings.jobsAbsenceSettings) {
            state.discordSyncSettings.jobsAbsenceSettings = current.discordSyncSettings.jobsAbsenceSettings;
        }
        if (current.discordSyncSettings.groupSyncSettings) {
            state.discordSyncSettings.groupSyncSettings = current.discordSyncSettings.groupSyncSettings;
        }

        selectedChange.value = current.discordSyncChanges?.changes.at(current.discordSyncChanges?.changes.length - 1);

        state.discordSyncSettings.qualificationsRoleFormat = current.discordSyncSettings.qualificationsRoleFormat;
    }
    if (current.settings) state.settings = current.settings;

    syncSnapshot();
}

watch(jobProps, (updatedJobProps, previousJobProps) => {
    if (
        previousJobProps &&
        (updatedJobProps?.logoFileId !== previousJobProps.logoFileId ||
            updatedJobProps?.logoFile?.filePath !== previousJobProps.logoFile?.filePath)
    ) {
        logoCacheBuster.value += 1;
    }

    setSettingsValues();
});

const hasRemoteJobPropsChange = ref(false);

async function refreshJobProps(): Promise<void> {
    await refresh();
    hasRemoteJobPropsChange.value = false;
}

// Job-property changes are broadcast through the notification stream. When
// the form is clean, update it immediately. Otherwise retain the local draft
// and let the user explicitly reload the authoritative server state.
watch(authJobProps, (updatedJobProps) => {
    const currentJobProps = jobProps.value;
    if (!updatedJobProps || !currentJobProps || updatedJobProps.job !== currentJobProps.job) return;

    const relevant = (p: JobProps) =>
        props.discord
            ? {
                  guild: p.discordGuildId,
                  settings: p.discordSyncSettings,
                  lastSync: p.discordLastSync,
                  changes: p.discordSyncChanges,
              }
            : {
                  color: p.livemapMarkerColor,
                  quickButtons: p.quickButtons,
                  radio: p.radioFrequency,
                  settings: p.settings,
                  logo: p.logoFileId,
              };
    if (JSON.stringify(relevant(updatedJobProps)) === JSON.stringify(relevant(currentJobProps))) return;

    // The current save updates this page from its SetJobProps response. Ignore
    // any stream event that races with that request to avoid a false conflict.
    if (isSubmitting.value) return;

    if (hasUnsavedChanges.value) {
        if (hasRemoteJobPropsChange.value) return;

        hasRemoteJobPropsChange.value = true;
        notifications.add({
            title: { key: 'notifications.settings.job_props.clientview_update.title', parameters: {} },
            description: { key: 'notifications.settings.job_props.clientview_update.content', parameters: {} },
            duration: 7500,
            type: NotificationType.INFO,
            actions: [
                {
                    label: { key: 'common.refresh', parameters: {} },
                    icon: 'i-mdi-refresh',
                    onClick: () => refreshJobProps(),
                },
            ],
        });
        return;
    }

    jobProps.value = { ...updatedJobProps };
});

const canEdit = can(props.discord ? 'settings.SettingsService/SetJobDiscordSettings' : 'settings.SettingsService/SetJobProps');

const dcConnectRequired = ref<boolean>(false);
const { data: userGuilds } = useAuthedLazyAsyncData('capabilities', 'settings-userguilds', ({ signal }) => listGuilds(signal), {
    immediate: props.discord && appConfig.discord.botEnabled,
    transform: (guilds) =>
        guilds.map((guild) => ({
            ...guild,
            avatar: {
                src: guild.icon ? `https://cdn.discordapp.com/icons/${guild.id}/${guild.icon}.png` : undefined,
                alt: guild.name,
            },
        })) ?? [],
    default: () => [] as Guild[],
});

async function listGuilds(signal: AbortSignal) {
    if (!canEdit.value) return [];

    try {
        const call = settingsSettingsClient.listUserGuilds({}, { abort: signal });
        const { response } = await call;

        return response.guilds;
    } catch (e) {
        handleGRPCError(e as RpcError);
        if ((e as Error).message.includes('ErrDiscordConnectRequired')) {
            dcConnectRequired.value = true;
        } else {
            dcConnectRequired.value = false;
        }

        return [];
    }
}

async function searchChannels() {
    if (!canEdit.value || !userGuilds.value || dcConnectRequired.value) return [];

    try {
        const call = settingsSettingsClient.listDiscordChannels({});
        const { response } = await call;

        return response.channels.sort((a, b) => a.position - b.position);
    } catch (e) {
        handleGRPCError(e as RpcError);
        return [];
    }
}

const route = useRoute();
const router = useRouter();

const selectedTab = computed({
    get: () => (route.query.tab === 'changes' ? 'changes' : 'settings'),
    set: (tab: string) => {
        router.push({ query: { ...route.query, tab }, hash: '#control-active-item' });
    },
});

const { onError } = useFormNavigation(
    schema,
    () => state,
    {
        livemapMarkerColor: 'jobprops',
        quickButtons: 'jobprops',
        radioFrequency: 'jobprops',
        settings: 'jobprops',
        discordGuildId: 'discord',
        discordSyncSettings: 'discord',
    },
    () => {
        if (props.discord) selectedTab.value = 'settings';
    },
);

const { resizeAndUpload } = useFileUploader((opts) => settingsSettingsClient.uploadJobLogo(opts), 'jobprops', 0);
const { uploadImages } = useImageUpload();

function handleJobLogoUpload(file: File | null | undefined): void {
    pendingJobLogo.value = file ?? undefined;
}

async function deleteJobLogo(): Promise<void> {
    if (isDeletingJobLogo.value) return;

    isDeletingJobLogo.value = true;
    try {
        await removeJobLogo({
            deleteLogo: async () => settingsSettingsClient.deleteJobLogo({}),
            jobProps: jobProps.value ?? null,
            setAuthJobProps: authStore.setJobProps,
            clearPendingLogo: () => (pendingJobLogo.value = undefined),
            notifySuccess: () =>
                notifications.add({
                    title: { key: 'notifications.action_successful.title', parameters: {} },
                    description: { key: 'notifications.action_successful.content', parameters: {} },
                    type: NotificationType.SUCCESS,
                }),
        });
    } finally {
        isDeletingJobLogo.value = false;
    }
}

const selectedChange = ref<DiscordSyncChange | undefined>();

const formRef = useTemplateRef('formRef');

const { submit, isSubmitting, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<z.output<typeof schema>>) => {
    await setJobProps({ ...state, ...event.data });
});

const confirmModal = overlay.create(ConfirmModal);
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar
                :title="props.discord ? $t('common.discord') : $t('components.settings.job_props.job_properties')"
            >
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <PartialsBackButton fallback-to="/settings" />

                    <UButton
                        v-if="!!jobProps && canEdit && (!props.discord || appConfig.discord.botEnabled)"
                        trailing-icon="i-mdi-content-save"
                        :disabled="!canSubmit || !hasUnsavedChanges"
                        :loading="isSubmitting"
                        :label="$t('common.save', 1)"
                        @click="() => formRef?.submit()"
                    />
                </template>
            </UDashboardNavbar>
        </template>

        <template #body>
            <StreamerModeAlert v-if="streamerMode" />
            <UAlert
                v-else-if="props.discord && !appConfig.discord.botEnabled"
                class="m-4"
                color="warning"
                :title="$t('components.settings.job_props.discord_sync_settings.disabled')"
            />
            <UForm v-else ref="formRef" :schema="schema" :state="state" @submit="submit" @error="onError">
                <DataErrorBlock
                    v-if="error"
                    :title="$t('common.unable_to_load', [$t('components.settings.job_props.job_properties')])"
                    :error="error"
                    :retry="refresh"
                />
                <DataNoDataBlock
                    v-else-if="!jobProps"
                    icon="i-mdi-tune"
                    :type="$t('components.settings.job_props.job_properties')"
                    :retry="refresh"
                />

                <template v-else-if="isRequestPending(status) || jobProps">
                    <div :class="props.discord ? 'w-full' : 'mx-auto flex max-w-(--ui-container) flex-col gap-4 p-4'">
                        <template v-if="!props.discord">
                            <div v-if="isRequestPending(status)" class="space-y-1 px-4">
                                <USkeleton v-for="idx in 5" :key="idx" class="h-20 w-full" />
                            </div>

                            <UPageCard
                                :title="$t('components.settings.job_props.job_properties')"
                                :description="$t('components.settings.job_props.your_job_properties')"
                            >
                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="logoFile"
                                    :label="$t('common.logo')"
                                    :description="$t('components.settings.job_props.logo_description')"
                                >
                                    <div
                                        v-if="jobProps.logoFile?.filePath"
                                        class="flex w-full flex-1 items-center justify-center"
                                    >
                                        <GenericImg
                                            class="mb-2 size-full max-h-50 min-h-50 max-w-50 min-w-50"
                                            :src="`/api/filestore/${jobProps.logoFile.filePath}?date=${logoCacheBuster}`"
                                            :alt="`${jobProps.jobLabel ?? jobProps.job} ${$t('common.logo')}`"
                                        />
                                    </div>

                                    <NotSupportedTabletBlock v-if="nuiEnabled" />
                                    <div v-else class="grid gap-2">
                                        <div class="flex flex-col gap-2 md:flex-row">
                                            <UFileUpload
                                                class="w-full flex-1 grow"
                                                position="inside"
                                                :model-value="pendingJobLogo"
                                                :disabled="!canSubmit || !canEdit"
                                                :accept="appConfig.fileUpload.types.images.join(',')"
                                                :placeholder="$t('common.image')"
                                                :label="$t('common.file_upload_label')"
                                                :description="$t('common.allowed_file_types')"
                                                :ui="{
                                                    base: 'min-h-50',
                                                    files: 'min-h-50 w-full',
                                                    file: 'flex min-h-50 items-center justify-center',
                                                    fileLeadingAvatar: 'size-50 max-h-50 rounded-lg',
                                                }"
                                                @update:model-value="($event) => handleJobLogoUpload($event)"
                                            />

                                            <UButton
                                                v-if="jobProps.logoFileId"
                                                class="grow-0"
                                                variant="outline"
                                                color="error"
                                                trailing-icon="i-mdi-clear"
                                                :disabled="isDeletingJobLogo"
                                                :loading="isDeletingJobLogo"
                                                :label="$t('common.remove')"
                                                @click="
                                                    () => {
                                                        confirmModal.open({
                                                            confirm: deleteJobLogo,
                                                        });
                                                    }
                                                "
                                            />
                                        </div>
                                        <PartialsContentGuidelinesAlert />
                                    </div>
                                </UFormField>

                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="livemapMarkerColor"
                                    :label="$t('components.settings.job_props.livemap_marker_color')"
                                    :description="$t('components.settings.job_props.livemap_marker_color_description')"
                                >
                                    <ColorPicker
                                        v-model="state.livemapMarkerColor"
                                        class="w-full"
                                        :disabled="!canSubmit || !canEdit"
                                    />
                                </UFormField>

                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="radioFrequency"
                                    :label="$t('common.radio_frequency')"
                                    :description="$t('components.settings.job_props.radio_frequency_description')"
                                >
                                    <UInput
                                        v-model="state.radioFrequency"
                                        v-maska
                                        class="w-full"
                                        type="text"
                                        :disabled="!canSubmit || !canEdit"
                                        :placeholder="$t('common.radio_frequency')"
                                        :label="$t('common.radio_frequency')"
                                        data-maska="0.9"
                                        data-maska-tokens="0:\d:multiple|9:\d:multiple"
                                    />
                                </UFormField>

                                <UFormField
                                    v-if="jobProps.quickButtons"
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="quickButtons"
                                    :label="$t('components.settings.job_props.quick_buttons')"
                                    :description="$t('components.settings.job_props.quick_buttons_description')"
                                >
                                    <div class="flex flex-col gap-2">
                                        <div class="space-y-4">
                                            <div class="flex items-center gap-2">
                                                <USwitch
                                                    v-model="state.quickButtons.penaltyCalculator"
                                                    :disabled="!canSubmit || !canEdit"
                                                />
                                                <span class="text-sm font-medium">{{
                                                    $t('components.penaltycalculator.title')
                                                }}</span>
                                            </div>
                                        </div>
                                    </div>
                                </UFormField>
                            </UPageCard>

                            <UPageCard :title="$t('components.settings.job_props.settings.absence.title')">
                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="settings.absencePastDays"
                                    :label="$t('components.settings.job_props.settings.absence.past_days')"
                                    :description="$t('components.settings.job_props.settings.absence.past_days_description')"
                                >
                                    <UInputNumber
                                        v-model="state.settings.absencePastDays"
                                        :disabled="!canSubmit || !canEdit"
                                        :min="0"
                                        :placeholder="$t('common.day', 2)"
                                        :label="$t('common.day', 2)"
                                    />
                                </UFormField>

                                <UFormField
                                    class="grid grid-cols-2 items-center gap-2"
                                    name="settings.absenceFutureDays"
                                    :label="$t('components.settings.job_props.settings.absence.future_days')"
                                    :description="$t('components.settings.job_props.settings.absence.future_days_description')"
                                >
                                    <UInputNumber
                                        v-model="state.settings.absenceFutureDays"
                                        :disabled="!canSubmit || !canEdit"
                                        :min="7"
                                        :max="186"
                                        :placeholder="$t('common.day', 2)"
                                        :label="$t('common.day', 2)"
                                    />
                                </UFormField>
                            </UPageCard>
                        </template>

                        <template v-else-if="appConfig.discord.botEnabled">
                            <UTabs
                                v-model="selectedTab"
                                class="w-full"
                                :items="[
                                    {
                                        label: $t('common.setting', 2),
                                        slot: 'settings' as const,
                                        value: 'settings',
                                        icon: 'i-mdi-cog',
                                    },
                                    {
                                        label: $t('components.settings.job_props.discord_sync_settings.sync_changes'),
                                        slot: 'changes' as const,
                                        value: 'changes',
                                        icon: 'i-mdi-difference-left',
                                    },
                                ]"
                                variant="link"
                                :unmount-on-hide="false"
                                :ui="{ content: 'p-4 flex flex-col gap-4 max-w-(--ui-container) mx-auto' }"
                            >
                                <template #settings>
                                    <div v-if="isRequestPending(status)" class="space-y-1 px-4">
                                        <USkeleton v-for="idx in 10" :key="idx" class="h-20 w-full" />
                                    </div>

                                    <UPageCard
                                        v-else-if="jobProps.discordSyncSettings"
                                        :title="$t('components.settings.job_props.discord_sync_settings.title')"
                                        :description="$t('components.settings.job_props.discord_sync_settings.subtitle')"
                                    >
                                        <template v-if="appConfig.discord.botEnabled" #links>
                                            <NotSupportedTabletBlock v-if="nuiEnabled" />
                                            <UButton
                                                v-else-if="canEdit"
                                                class="mt-1"
                                                block
                                                color="neutral"
                                                trailing-icon="i-mdi-robot"
                                                :disabled="!canSubmit || !canEdit"
                                                to="/api/discord/invite-bot"
                                                external
                                                :label="$t('components.settings.job_props.discord_sync_settings.invite_bot')"
                                            />
                                        </template>

                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordGuildId"
                                            :label="$t('components.settings.job_props.discord_sync_settings.discord_guild_id')"
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.discord_guild_id_description',
                                                )
                                            "
                                        >
                                            <template v-if="nuiEnabled || dcConnectRequired">
                                                <NotSupportedTabletBlock v-if="nuiEnabled" />
                                                <UButton
                                                    v-else-if="dcConnectRequired"
                                                    icon="i-mdi-connection"
                                                    :label="$t('common.connect')"
                                                    @click="
                                                        async () => {
                                                            await navigateTo(
                                                                generateDiscordConnectURL(
                                                                    'discord',
                                                                    '/settings/props?tab=discord#',
                                                                ),
                                                                { external: true },
                                                            );
                                                        }
                                                    "
                                                />

                                                <div v-if="state.discordGuildId" class="mt-2">{{ state.discordGuildId }}</div>
                                            </template>
                                            <USelectMenu
                                                v-else
                                                v-model="state.discordGuildId"
                                                class="w-full"
                                                :items="userGuilds"
                                                :filter-fields="['name', 'id']"
                                                :placeholder="
                                                    $t('components.settings.job_props.discord_sync_settings.discord_guild_id')
                                                "
                                                value-key="id"
                                                :disabled="!canSubmit || !canEdit || userGuilds?.length === 0"
                                                size="lg"
                                            >
                                                <template #default>
                                                    <div class="inline-flex items-center gap-2">
                                                        <UAvatar
                                                            :src="userGuilds?.find((g) => g.id === state.discordGuildId)?.icon"
                                                            :alt="userGuilds?.find((g) => g.id === state.discordGuildId)?.name"
                                                        />

                                                        <span class="truncate">{{
                                                            userGuilds?.find((g) => g.id === state.discordGuildId)?.name ??
                                                            (state.discordGuildId !== '' ? state.discordGuildId : '&nbsp;')
                                                        }}</span>
                                                    </div>
                                                </template>

                                                <template #item-label="{ item }">
                                                    <div class="inline-flex items-center gap-2">
                                                        <UAvatar :src="item.icon" :alt="item.name" />

                                                        <span class="truncate">{{ item.name }}</span>
                                                    </div>
                                                </template>

                                                <template #empty>
                                                    {{ $t('common.not_found', [$t('common.discord_guild', 2)]) }}
                                                </template>
                                            </USelectMenu>
                                            <p v-if="jobProps.discordLastSync" class="mt-2 text-xs">
                                                {{ $t('components.settings.job_props.discord_sync_settings.last_sync') }}:
                                                <GenericTime :value="jobProps.discordLastSync" />
                                            </p>
                                        </UFormField>

                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordSyncSettings.dryRun"
                                            :label="$t('components.settings.job_props.discord_sync_settings.dry_run')"
                                            :description="
                                                $t('components.settings.job_props.discord_sync_settings.dry_run_description')
                                            "
                                        >
                                            <USwitch
                                                v-model="state.discordSyncSettings.dryRun"
                                                :disabled="!canSubmit || !canEdit"
                                            />
                                        </UFormField>

                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordSyncSettings.statusLog"
                                            :label="$t('components.settings.job_props.discord_sync_settings.status_log')"
                                            :description="
                                                $t('components.settings.job_props.discord_sync_settings.status_log_description')
                                            "
                                        >
                                            <USwitch
                                                v-model="state.discordSyncSettings.statusLog"
                                                :disabled="!canSubmit || !canEdit"
                                            />
                                        </UFormField>

                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordSyncSettings.statusLogSettings.channelId"
                                            :label="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.status_log_settings.channel_id',
                                                )
                                            "
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.status_log_settings.channel_id_description',
                                                )
                                            "
                                        >
                                            <SelectMenu
                                                v-model="state.discordSyncSettings.statusLogSettings!.channelId"
                                                class="w-full"
                                                name="discordSyncSettings.statusLogSettings.channelId"
                                                :disabled="
                                                    !state.discordGuildId ||
                                                    !state.discordSyncSettings.statusLog ||
                                                    !canSubmit ||
                                                    !canEdit
                                                "
                                                :searchable="
                                                    async () =>
                                                        searchChannels().then((channels) =>
                                                            channels.map((c) => ({
                                                                id: c.id,
                                                                type: 'item' as const,
                                                                label: `${c.name} (${c.id})`,
                                                                item: c,
                                                            })),
                                                        )
                                                "
                                                searchable-key="settings-jobprops-discord-channels"
                                                :filter-fields="['name']"
                                                :search-input="{ placeholder: $t('common.search_field') }"
                                                value-key="id"
                                                nullable
                                                :placeholder="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.status_log_settings.channel_id',
                                                    )
                                                "
                                            >
                                                <template #empty>
                                                    {{ $t('common.not_found', [$t('common.channel', 1)]) }}
                                                </template>
                                            </SelectMenu>
                                        </UFormField>

                                        <UAlert
                                            :ui="{
                                                icon: 'size-6',
                                            }"
                                            icon="i-mdi-information-outline"
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.discord_sync_command_info.description',
                                                )
                                            "
                                            variant="subtle"
                                        />
                                    </UPageCard>

                                    <UPageCard
                                        :title="$t('components.settings.job_props.discord_sync_features.title')"
                                        :description="$t('components.settings.job_props.discord_sync_features.subtitle')"
                                    >
                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="discordSyncSettings.userInfoSync"
                                            :label="$t('components.settings.job_props.discord_sync_settings.user_info_sync')"
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.user_info_sync_description',
                                                )
                                            "
                                        >
                                            <USwitch
                                                v-model="state.discordSyncSettings.userInfoSync"
                                                :disabled="!canSubmit || !canEdit"
                                            />
                                        </UFormField>

                                        <template v-if="jobProps.discordSyncSettings?.userInfoSyncSettings">
                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.gradeRoleFormat"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.grade_role_format.title',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.grade_role_format.description',
                                                    )
                                                "
                                            >
                                                <FormatBuilder
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings.gradeRoleFormat"
                                                    :disabled="!canSubmit || !canEdit"
                                                    :extensions="[
                                                        {
                                                            label: $t(
                                                                'components.settings.job_props.discord_sync_settings.user_info_sync_settings.grade_role_format.grade_single',
                                                            ),
                                                            value: 'grade_single',
                                                        },
                                                        {
                                                            label: $t(
                                                                'components.settings.job_props.discord_sync_settings.user_info_sync_settings.grade_role_format.grade',
                                                            ),
                                                            value: 'grade',
                                                        },
                                                        {
                                                            label: $t(
                                                                'components.settings.job_props.discord_sync_settings.user_info_sync_settings.grade_role_format.grade_label',
                                                            ),
                                                            value: 'grade_label',
                                                        },
                                                    ]"
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.employeeRoleEnabled"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.employee_role_enabled',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.employee_role_enabled_description',
                                                    )
                                                "
                                            >
                                                <USwitch
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings.employeeRoleEnabled"
                                                    :disabled="
                                                        !state.discordSyncSettings.userInfoSync || !canSubmit || !canEdit
                                                    "
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.employeeRoleFormat"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.employee_role_format',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.employee_role_format_description',
                                                    )
                                                "
                                            >
                                                <FormatBuilder
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings!.employeeRoleFormat"
                                                    :disabled="
                                                        !state.discordSyncSettings.userInfoSync ||
                                                        !state.discordSyncSettings.userInfoSyncSettings?.employeeRoleEnabled ||
                                                        !canSubmit ||
                                                        !canEdit
                                                    "
                                                    :extensions="[{ label: $t('common.job_name'), value: 'job' }]"
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.unemployedEnabled"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_enabled',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_enabled_description',
                                                    )
                                                "
                                            >
                                                <USwitch
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings.unemployedEnabled"
                                                    :disabled="!state.discordSyncSettings.userInfoSync"
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.unemployedMode"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_mode',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_mode_description',
                                                    )
                                                "
                                            >
                                                <ClientOnly>
                                                    <USelectMenu
                                                        v-model="state.discordSyncSettings.userInfoSyncSettings.unemployedMode"
                                                        class="w-full"
                                                        :disabled="
                                                            !state.discordSyncSettings.userInfoSync ||
                                                            !state.discordSyncSettings.userInfoSyncSettings.unemployedEnabled ||
                                                            !canSubmit ||
                                                            !canEdit
                                                        "
                                                        value-key="value"
                                                        :items="[
                                                            {
                                                                label: $t(
                                                                    'enums.settings.UserInfoSyncUnemployedMode.GIVE_ROLE',
                                                                ),
                                                                value: UserInfoSyncUnemployedMode.GIVE_ROLE,
                                                            },
                                                            {
                                                                label: $t(
                                                                    'enums.settings.UserInfoSyncUnemployedMode.GIVE_ROLE',
                                                                ),
                                                                value: UserInfoSyncUnemployedMode.KICK,
                                                            },
                                                        ]"
                                                        :search-input="{ placeholder: $t('common.search_field') }"
                                                    >
                                                        <template #default>
                                                            {{
                                                                $t(
                                                                    `enums.settings.UserInfoSyncUnemployedMode.${
                                                                        UserInfoSyncUnemployedMode[
                                                                            state.discordSyncSettings.userInfoSyncSettings
                                                                                .unemployedMode ?? 0
                                                                        ]
                                                                    }`,
                                                                )
                                                            }}
                                                        </template>

                                                        <template #item-label="{ item }">
                                                            {{
                                                                $t(
                                                                    `enums.settings.UserInfoSyncUnemployedMode.${UserInfoSyncUnemployedMode[item.value]}`,
                                                                )
                                                            }}
                                                        </template>
                                                    </USelectMenu>
                                                </ClientOnly>
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.unemployedRoleName"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_role_name',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_role_name_description',
                                                    )
                                                "
                                            >
                                                <UInput
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings.unemployedRoleName"
                                                    class="w-full"
                                                    type="text"
                                                    name="unemployedRoleName"
                                                    :disabled="
                                                        !state.discordSyncSettings.userInfoSync ||
                                                        !state.discordSyncSettings.userInfoSyncSettings.unemployedEnabled ||
                                                        !canSubmit ||
                                                        !canEdit
                                                    "
                                                    :placeholder="
                                                        $t(
                                                            'components.settings.job_props.discord_sync_settings.user_info_sync_settings.unemployed_role_name',
                                                        )
                                                    "
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.syncNicknames"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.sync_nicknames',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.sync_nicknames_description',
                                                    )
                                                "
                                            >
                                                <USwitch
                                                    v-model="state.discordSyncSettings.userInfoSyncSettings.syncNicknames"
                                                    :disabled="!canSubmit || !canEdit"
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.userInfoSyncSettings.groupMapping"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.title',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.description',
                                                    )
                                                "
                                            >
                                                <div class="flex flex-col gap-1">
                                                    <div
                                                        v-for="(_, idx) in state.discordSyncSettings.userInfoSyncSettings
                                                            .groupMapping"
                                                        :key="idx"
                                                        class="flex items-center gap-1"
                                                    >
                                                        <div class="flex flex-col gap-1">
                                                            <UFormField
                                                                class="flex-1"
                                                                :name="`discordSyncSettings.userInfoSyncSettings.groupMapping.${idx}.name`"
                                                                :label="
                                                                    $t(
                                                                        'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.name',
                                                                    )
                                                                "
                                                            >
                                                                <UInput
                                                                    v-model="
                                                                        state.discordSyncSettings.userInfoSyncSettings
                                                                            .groupMapping[idx]!.name
                                                                    "
                                                                    class="w-full"
                                                                    :name="`userInfoSyncSettings.${idx}.name`"
                                                                    type="text"
                                                                    :disabled="
                                                                        !state.discordSyncSettings.userInfoSync ||
                                                                        !canSubmit ||
                                                                        !canEdit
                                                                    "
                                                                    :placeholder="
                                                                        $t(
                                                                            'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.name',
                                                                        )
                                                                    "
                                                                />
                                                            </UFormField>

                                                            <div class="flex flex-row gap-1">
                                                                <UFormField
                                                                    class="flex-1"
                                                                    :name="`discordSyncSettings.userInfoSyncSettings.groupMapping.${idx}.fromGrade`"
                                                                    :label="
                                                                        $t(
                                                                            'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.from_grade',
                                                                        )
                                                                    "
                                                                >
                                                                    <UInputNumber
                                                                        v-model="
                                                                            state.discordSyncSettings.userInfoSyncSettings
                                                                                .groupMapping[idx]!.fromGrade
                                                                        "
                                                                        class="w-full"
                                                                        :name="`discordSyncSettings.userInfoSyncSettings.${idx}.fromGrade`"
                                                                        :min="appConfig.game.startJobGrade"
                                                                        :disabled="
                                                                            !state.discordSyncSettings.userInfoSync ||
                                                                            !canSubmit ||
                                                                            !canEdit
                                                                        "
                                                                        :placeholder="
                                                                            $t(
                                                                                'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.from_grade',
                                                                            )
                                                                        "
                                                                    />
                                                                </UFormField>

                                                                <UFormField
                                                                    class="flex-1"
                                                                    :name="`discordSyncSettings.userInfoSyncSettings.groupMapping.${idx}.toGrade`"
                                                                    :label="
                                                                        $t(
                                                                            'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.to_grade',
                                                                        )
                                                                    "
                                                                >
                                                                    <UInputNumber
                                                                        v-model="
                                                                            state.discordSyncSettings.userInfoSyncSettings
                                                                                .groupMapping[idx]!.toGrade
                                                                        "
                                                                        class="w-full"
                                                                        :name="`userInfoSyncSettings.${idx}.toGrade`"
                                                                        :min="appConfig.game.startJobGrade"
                                                                        :disabled="
                                                                            !state.discordSyncSettings.userInfoSync ||
                                                                            !canSubmit ||
                                                                            !canEdit
                                                                        "
                                                                        :placeholder="
                                                                            $t(
                                                                                'components.settings.job_props.discord_sync_settings.user_info_sync_settings.group_mapping.to_grade',
                                                                            )
                                                                        "
                                                                    />
                                                                </UFormField>
                                                            </div>
                                                        </div>

                                                        <UButton
                                                            v-if="canEdit"
                                                            :disabled="!canSubmit"
                                                            color="error"
                                                            icon="i-mdi-remove"
                                                            @click="
                                                                () =>
                                                                    state.discordSyncSettings?.userInfoSyncSettings.groupMapping.splice(
                                                                        idx,
                                                                        1,
                                                                    )
                                                            "
                                                        />
                                                    </div>
                                                </div>

                                                <UButton
                                                    v-if="canEdit"
                                                    :class="
                                                        state.discordSyncSettings?.userInfoSyncSettings.groupMapping.length
                                                            ? 'mt-2'
                                                            : ''
                                                    "
                                                    :disabled="!canSubmit"
                                                    icon="i-mdi-plus"
                                                    @click="
                                                        () =>
                                                            state.discordSyncSettings?.userInfoSyncSettings.groupMapping.push({
                                                                name: '',
                                                                fromGrade: appConfig.game.startJobGrade,
                                                                toGrade: appConfig.game.startJobGrade,
                                                            })
                                                    "
                                                />
                                            </UFormField>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.jobsAbsence"
                                                :label="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.jobs_absence_settings.jobs_absence_role_enabled',
                                                    )
                                                "
                                                :description="
                                                    $t(
                                                        'components.settings.job_props.discord_sync_settings.jobs_absence_settings.jobs_absence_role_enabled_description',
                                                    )
                                                "
                                            >
                                                <USwitch
                                                    v-model="state.discordSyncSettings.jobsAbsence"
                                                    :disabled="
                                                        !state.discordSyncSettings.userInfoSync || !canSubmit || !canEdit
                                                    "
                                                />
                                            </UFormField>

                                            <template v-if="jobProps.discordSyncSettings.jobsAbsenceSettings">
                                                <UFormField
                                                    class="grid grid-cols-2 items-center gap-2"
                                                    name="discordSyncSettings.jobsAbsenceSettings.absenceRole"
                                                    :label="
                                                        $t(
                                                            'components.settings.job_props.discord_sync_settings.jobs_absence_settings.jobs_absence_role_name',
                                                        )
                                                    "
                                                    :description="
                                                        $t(
                                                            'components.settings.job_props.discord_sync_settings.jobs_absence_settings.jobs_absence_role_name_description',
                                                        )
                                                    "
                                                >
                                                    <UInput
                                                        v-model="state.discordSyncSettings.jobsAbsenceSettings.absenceRole"
                                                        class="w-full"
                                                        type="text"
                                                        name="discordSyncSettings.jobsAbsenceSettings.absenceRole"
                                                        :disabled="
                                                            !state.discordSyncSettings.userInfoSync ||
                                                            !state.discordSyncSettings.jobsAbsence ||
                                                            !canSubmit ||
                                                            !canEdit
                                                        "
                                                        :placeholder="
                                                            $t(
                                                                'components.settings.job_props.discord_sync_settings.jobs_absence_settings.jobs_absence_role_name',
                                                            )
                                                        "
                                                    />
                                                </UFormField>
                                            </template>

                                            <UFormField
                                                class="grid grid-cols-2 items-center gap-2"
                                                name="discordSyncSettings.qualificationsRoleFormat"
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
                                                    v-model="state.discordSyncSettings.qualificationsRoleFormat"
                                                    :disabled="!canSubmit || !canEdit"
                                                    :extensions="[
                                                        { label: $t('common.qualification_name'), value: 'name' },
                                                        { label: $t('common.abbreviation'), value: 'abbr' },
                                                    ]"
                                                />
                                            </UFormField>
                                        </template>
                                    </UPageCard>

                                    <UPageCard
                                        v-if="jobProps.discordSyncSettings?.groupSyncSettings"
                                        :title="
                                            $t('components.settings.job_props.discord_sync_settings.group_sync_settings.title')
                                        "
                                        :description="
                                            $t(
                                                'components.settings.job_props.discord_sync_settings.group_sync_settings.subtitle',
                                            )
                                        "
                                    >
                                        <UFormField
                                            class="grid grid-cols-2 items-center gap-2"
                                            name="groupSyncSettingsIgnoredIds"
                                            :label="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.group_sync_settings.ignored_role_ids.title',
                                                )
                                            "
                                            :description="
                                                $t(
                                                    'components.settings.job_props.discord_sync_settings.group_sync_settings.ignored_role_ids.description',
                                                )
                                            "
                                        >
                                            <div class="flex flex-col gap-1">
                                                <div
                                                    v-for="(_, idx) in state.discordSyncSettings.groupSyncSettings
                                                        .ignoredRoleIds"
                                                    :key="idx"
                                                    class="flex items-center gap-1"
                                                >
                                                    <UFormField
                                                        class="flex-1"
                                                        :name="`discordSyncSettings.groupSyncSettings.ignoredRoleIds.${idx}.name`"
                                                    >
                                                        <UInput
                                                            v-model="
                                                                state.discordSyncSettings.groupSyncSettings.ignoredRoleIds[idx]
                                                            "
                                                            class="w-full"
                                                            :name="`groupSyncSettingsIgnoredIds.${idx}`"
                                                            type="text"
                                                            :disabled="!canSubmit || !canEdit"
                                                            :placeholder="
                                                                $t(
                                                                    'components.settings.job_props.discord_sync_settings.group_sync_settings.ignored_role_ids.field',
                                                                )
                                                            "
                                                        />
                                                    </UFormField>

                                                    <UButton
                                                        v-if="canEdit"
                                                        :disabled="!canSubmit"
                                                        icon="i-mdi-remove"
                                                        color="error"
                                                        @click="
                                                            () =>
                                                                state.discordSyncSettings?.groupSyncSettings.ignoredRoleIds.splice(
                                                                    idx,
                                                                    1,
                                                                )
                                                        "
                                                    />
                                                </div>
                                            </div>

                                            <UButton
                                                v-if="canEdit"
                                                :class="
                                                    state.discordSyncSettings?.groupSyncSettings.ignoredRoleIds.length
                                                        ? 'mt-2'
                                                        : ''
                                                "
                                                :disabled="!canSubmit"
                                                icon="i-mdi-plus"
                                                @click="
                                                    () => state.discordSyncSettings?.groupSyncSettings.ignoredRoleIds.push('')
                                                "
                                            />
                                        </UFormField>
                                    </UPageCard>
                                </template>
                                <template #changes>
                                    <UPageCard
                                        v-if="jobProps.discordSyncChanges"
                                        :title="$t('components.settings.job_props.discord_sync_settings.sync_changes')"
                                        :description="
                                            $t('components.settings.job_props.discord_sync_settings.sync_changes_description')
                                        "
                                    >
                                        <div>
                                            <ClientOnly>
                                                <USelectMenu
                                                    v-model="selectedChange"
                                                    class="w-full"
                                                    :items="jobProps.discordSyncChanges.changes"
                                                    :search-input="{ placeholder: $t('common.search_field') }"
                                                >
                                                    <template #default>
                                                        {{ $d(toDate(selectedChange?.time), 'short') }}
                                                    </template>

                                                    <template #item-label="{ item }">
                                                        {{ $d(toDate(item.time), 'short') }}
                                                    </template>
                                                </USelectMenu>
                                            </ClientOnly>

                                            <LazyPartialsCodeDiff
                                                class="codediff"
                                                theme="dark"
                                                :old-string="jobProps.discordSyncChanges.changes[0]?.plan ?? ''"
                                                :new-string="selectedChange?.plan ?? ''"
                                                :filename="$d(toDate(jobProps.discordSyncChanges.changes[0]?.time), 'short')"
                                                :new-filename="$d(toDate(selectedChange?.time), 'short')"
                                                output-format="side-by-side"
                                                trim
                                            >
                                                <template #stat="{ stat }">
                                                    <span class="diff-stat-added"
                                                        >+{{ stat.additionsNum }} {{ $t('common.additions') }}</span
                                                    >
                                                    <span class="diff-stat-deleted"
                                                        >-{{ stat.deletionsNum }} {{ $t('common.deletions') }}</span
                                                    >
                                                </template>
                                            </LazyPartialsCodeDiff>
                                        </div>
                                    </UPageCard>
                                </template>
                            </UTabs>
                        </template>
                    </div>
                </template>
            </UForm>
        </template>
    </UDashboardPanel>
</template>

<style scoped>
.codediff:deep(.diff-commandbar) {
    display: none;
}
</style>
