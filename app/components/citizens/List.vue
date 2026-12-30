<script lang="ts" setup>
import { UButton, UTooltip } from '#components';
import type { Form, TableColumn } from '@nuxt/ui';
import { vMaska } from 'maska/vue';
import { h } from 'vue';
import { z } from 'zod';
import { sexToTextColor } from '~/components/partials/citizens/helpers';
import WantedBadge from '~/components/partials/WantedBadge.vue';
import PhoneNumberBlock from '~/components/partials/citizens/PhoneNumberBlock.vue';
import ProfilePictureImg from '~/components/partials/citizens/ProfilePictureImg.vue';
import DataErrorBlock from '~/components/partials/data/DataErrorBlock.vue';
import Pagination from '~/components/partials/Pagination.vue';
import TableSortButton from '~/components/partials/TableSortButton.vue';
import { HELP_GUIDE_ACTION_EVENT, type HelpGuideActionDetail } from '~/composables/useHelpGuides';
import { useClipboardStore } from '~/stores/clipboard';
import { getCitizensCitizensClient, getSettingsSystemClient } from '~~/gen/ts/clients';
import type { SortByColumn } from '~~/gen/ts/resources/common/database/database';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import type { User } from '~~/gen/ts/resources/users/user';
import type { ListCitizensRequest, ListCitizensResponse } from '~~/gen/ts/services/citizens/citizens';

const { t } = useI18n();

const { attr, can } = useAuth();
const canTriggerUserSync = can('internal.Superuser/ConfigAdmin');

const { display } = useAppConfig();

const clipboardStore = useClipboardStore();
const { open: openClipboardModal } = useClipboardModal();
const notifications = useNotificationsStore();

const citizensCitizensClient = await getCitizensCitizensClient();

const schema = z.object({
    name: z.string().max(64).optional(),
    phoneNumber: z.string().max(20).optional(),
    wanted: z.coerce.boolean().optional(),
    trafficInfractionPoints: z.coerce.number().nonnegative().optional(),
    openFines: z.coerce.number().nonnegative().optional(),
    dateofbirth: z.string().max(10).optional(),
    height: z.coerce.number().nonnegative().array().max(2).default([0, 250]),

    sorting: z
        .object({
            columns: z
                .custom<SortByColumn>()
                .array()
                .max(3)
                .default([
                    {
                        id: 'name',
                        desc: false,
                    },
                ]),
        })
        .default({ columns: [{ id: 'name', desc: false }] }),
    page: pageNumberSchema,
});

type Schema = z.output<typeof schema>;

const query = useSearchForm('citizens', schema);

const formRef = useTemplateRef<Form<typeof schema>>('formRef');
const { validatedQuery, commitValidatedQuery } = useFormSearchValidation<typeof schema>(query, formRef);

const citizensKey = computed(() => `citizens-${JSON.stringify(validatedQuery.value)}`);

const { data, status, refresh, error } = useAuthedLazyAsyncData('userState', citizensKey, ({ signal }) =>
    listCitizens(validatedQuery.value, signal),
);

async function listCitizens(values: Schema, signal: AbortSignal): Promise<ListCitizensResponse> {
    try {
        const req: ListCitizensRequest = {
            pagination: {
                offset: calculateOffset(values.page, data.value?.pagination),
            },
            sort: values.sorting,
            propertyFilters: [],
            search: values.name ?? '',
        };
        if (values.wanted) {
            req.wanted = values.wanted;
        }
        if (values.phoneNumber) {
            req.phoneNumber = values.phoneNumber;
        }
        if (values.trafficInfractionPoints) {
            req.trafficInfractionPoints = values.trafficInfractionPoints ?? 0;
        }
        if (values.openFines) {
            req.openFines = values.openFines ?? 0;
        }
        if (values.dateofbirth) {
            req.dateofbirth = values.dateofbirth;
        }
        if (values.height[0] && values.height[0] > 0) {
            req.minHeight = values.height[0];
        }
        if (values.height[1] && values.height[1] < 250) {
            req.maxHeight = values.height[1];
        }

        const call = citizensCitizensClient.listCitizens(req, { abort: signal });
        const { response } = await call;

        return response;
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
}

const numberFormatter = useDisplayNumberFormat();

async function onHelpGuideAction(event: Event): Promise<void> {
    const action = event instanceof CustomEvent ? (event.detail as HelpGuideActionDetail | undefined) : undefined;
    if (action?.actionId !== 'citizens-open-first-profile' || action.phase !== 'enter') return;

    const firstCitizen = data.value?.users?.[0];
    if (firstCitizen?.userId === undefined) return;

    await navigateTo({ name: 'citizens-id', params: { id: String(firstCitizen.userId) } });
}

onMounted(() => window.addEventListener(HELP_GUIDE_ACTION_EVENT, onHelpGuideAction));
onBeforeUnmount(() => window.removeEventListener(HELP_GUIDE_ACTION_EVENT, onHelpGuideAction));

function addToClipboard(user: User): void {
    const added = clipboardStore.addUser(user);

    notifications.add({
        title: {
            key: added ? 'notifications.clipboard.citizen_add.title' : 'notifications.clipboard.limit_reached.title',
            parameters: {},
        },
        description: {
            key: added ? 'notifications.clipboard.citizen_add.content' : 'notifications.clipboard.limit_reached.content',
            parameters: {},
        },
        duration: 3250,
        type: added ? NotificationType.INFO : NotificationType.WARNING,
        actions: added
            ? []
            : [
                  {
                      label: { key: 'common.open', parameters: {} },
                      icon: 'i-mdi-clipboard-list-outline',
                      onClick: () => void openClipboardModal(),
                  },
              ],
    });
}

const columns = computed(() =>
    (
        [
            {
                accessorKey: 'name',
                header: ({ column }) => {
                    return h(TableSortButton, {
                        column,
                        label: t('common.name'),
                    });
                },
            },
            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.wanted').value
                ? {
                      accessorKey: 'wanted',
                      header: t('common.wanted'),
                      cell: ({ row }) =>
                          row.original.props?.wanted ? h(WantedBadge, { wanted: true, variant: 'short' }) : undefined,
                  }
                : undefined,
            {
                accessorKey: 'jobLabel',
                header: t('common.job'),
                meta: {
                    class: {
                        td: 'hidden lg:table-cell',
                        th: 'hidden lg:table-cell',
                    },
                },
                cell: ({ row }) =>
                    h(
                        UTooltip,
                        {
                            text: row.original.props?.jobGrade
                                ? `${row.original.props?.jobGrade.label} (${row.original.props?.jobGradeNumber ?? 0})`
                                : '',
                        },
                        [
                            h(
                                'span',
                                `${row.original.jobLabel}${row.original.props?.jobName || row.original.props?.jobGradeNumber ? '*' : ''}`,
                            ),
                        ],
                    ),
            },
            {
                accessorKey: 'sex',
                header: t('common.sex_short'),
                meta: {
                    class: {
                        td: 'hidden lg:table-cell',
                        th: 'hidden lg:table-cell',
                    },
                },
                cell: ({ row }) =>
                    h(
                        'span',
                        { class: sexToTextColor(row.original.sex ?? '') },
                        row.original.sex?.toUpperCase() ?? t('common.na'),
                    ),
            },
            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.phone_number').value
                ? {
                      accessorKey: 'phoneNumber',
                      header: t('common.phone_number'),
                      cell: ({ row }) => h(PhoneNumberBlock, { number: row.original.phoneNumber, hideNaText: true }),
                  }
                : undefined,
            {
                accessorKey: 'dateofbirth',
                header: t('common.date_of_birth'),
                meta: {
                    class: {
                        td: 'hidden lg:table-cell',
                        th: 'hidden lg:table-cell',
                    },
                },
                cell: ({ row }) => row.original.dateofbirth,
            },
            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.traffic_infraction_points').value
                ? {
                      accessorKey: 'trafficInfractionPoints',
                      header: ({ column }) => {
                          return h(TableSortButton, {
                              column,
                              label: t('common.traffic_infraction_points', 2),
                          });
                      },
                      cell: ({ row }) => row.original.props?.trafficInfractionPoints ?? 0,
                  }
                : undefined,
            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.open_fines').value
                ? {
                      accessorKey: 'openFines',
                      header: ({ column }) => {
                          return h(TableSortButton, {
                              column,
                              label: t('common.fine', 2),
                          });
                      },
                      cell: ({ row }) =>
                          row.original.props?.openFines !== undefined && row.original.props?.openFines > 0
                              ? numberFormatter.format(row.original.props?.openFines)
                              : '',
                  }
                : undefined,
            {
                accessorKey: 'height',
                header: t('common.height'),
                meta: {
                    class: {
                        td: 'hidden lg:table-cell',
                        th: 'hidden lg:table-cell',
                    },
                },
                cell: ({ row }) => (row.original.height ? `${row.original.height}cm` : ''),
            },
            can('citizens.CitizensService/GetUser').value
                ? {
                      id: 'actions',
                      cell: ({ row }) =>
                          h('div', {}, [
                              canTriggerUserSync.value
                                  ? h(UTooltip, { text: t('common.request_sync') }, [
                                        h(UButton, {
                                            variant: 'link',
                                            icon: 'i-mdi-sync',
                                            onClick: async () => {
                                                if (!row.original.userId) return;

                                                try {
                                                    const settingsSystemClient = await getSettingsSystemClient();
                                                    await settingsSystemClient.triggerUserSync({
                                                        userId: [row.original.userId],
                                                        identifiers: [],
                                                    });

                                                    notifications.add({
                                                        title: { key: 'notifications.action_successful.title', parameters: {} },
                                                        description: {
                                                            key: 'notifications.action_successful.content',
                                                            parameters: {},
                                                        },
                                                        type: NotificationType.SUCCESS,
                                                    });
                                                } catch (e) {
                                                    handleGRPCError(e as RpcError);
                                                }
                                            },
                                        }),
                                    ])
                                  : null,
                              h(UTooltip, { text: t('components.clipboard.clipboard_button.add') }, [
                                  h(UButton, {
                                      variant: 'link',
                                      icon: 'i-mdi-clipboard-plus',
                                      onClick: () => addToClipboard(row.original),
                                  }),
                              ]),
                              h(UTooltip, { text: t('common.show') }, [
                                  h(UButton, {
                                      variant: 'link',
                                      icon: 'i-mdi-eye',
                                      to: {
                                          name: 'citizens-id',
                                          params: { id: row.original.userId ?? 0 },
                                      },
                                  }),
                              ]),
                          ]),
                  }
                : undefined,
        ] as TableColumn<User>[]
    ).filter((c) => c !== undefined),
);

const inputRef = useTemplateRef('inputRef');
const focusInput = () => inputRef.value?.inputRef?.focus();

defineShortcuts({
    '/': focusInput,
});
</script>

<template>
    <UDashboardPanel :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar :title="$t('pages.citizens.title')">
                <template #leading>
                    <UDashboardSidebarCollapse />
                </template>

                <template #right>
                    <UButton
                        v-if="can('citizens.LabelsService/CreateOrUpdateLabel').value"
                        :label="$t('common.label', 2)"
                        icon="i-mdi-tag"
                        to="/citizens/labels"
                    />
                </template>
            </UDashboardNavbar>

            <UDashboardToolbar>
                <UForm
                    ref="formRef"
                    data-tour="citizens-search"
                    class="my-2 flex w-full flex-1 flex-col gap-2"
                    :schema="schema"
                    :state="query"
                    @submit="commitValidatedQuery"
                >
                    <div class="flex flex-1 flex-row gap-2">
                        <UFormField class="flex-1" :label="$t('common.search')" name="name">
                            <UInput
                                ref="inputRef"
                                v-model="query.name"
                                class="w-full"
                                type="text"
                                name="name"
                                :placeholder="`${$t('common.citizen', 1)} ${$t('common.name')}`"
                                leading-icon="i-mdi-search"
                            >
                                <template #trailing>
                                    <UKbd value="/" />
                                </template>
                            </UInput>
                        </UFormField>

                        <UFormField name="dateofbirth" :label="$t('common.date_of_birth')">
                            <UInput
                                v-model="query.dateofbirth"
                                v-maska
                                class="w-full"
                                type="text"
                                name="dateofbirth"
                                placeholder="DD.MM.YYYY"
                                data-maska="##.##.####"
                            />
                        </UFormField>

                        <UFormField
                            v-if="attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.wanted').value"
                            class="flex flex-initial flex-col"
                            name="wanted"
                            :label="$t('common.only_wanted')"
                            :ui="{ container: 'flex-1 flex' }"
                        >
                            <div class="flex flex-1 items-center">
                                <USwitch v-model="query.wanted" />
                            </div>
                        </UFormField>
                    </div>

                    <UCollapsible :unmount-on-hide="false">
                        <UButton
                            class="group"
                            data-tour="citizens-advanced-search"
                            color="neutral"
                            variant="ghost"
                            trailing-icon="i-mdi-chevron-down"
                            :label="$t('common.advanced_search')"
                            :ui="{
                                trailingIcon: 'group-data-[state=open]:rotate-180 transition-transform duration-200',
                            }"
                            block
                        />

                        <template #content>
                            <div class="flex flex-col gap-1">
                                <div class="flex flex-row gap-2">
                                    <UFormField
                                        v-if="
                                            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.phone_number')
                                                .value
                                        "
                                        class="flex-1"
                                        name="phoneNumber"
                                        :label="$t('common.phone_number')"
                                    >
                                        <UInput
                                            v-model="query.phoneNumber"
                                            class="w-full"
                                            type="tel"
                                            name="phoneNumber"
                                            :placeholder="$t('common.phone_number')"
                                        />
                                    </UFormField>

                                    <UFormField class="flex-1" name="height" :label="$t('common.height')">
                                        <div class="flex w-full flex-col items-center gap-1 pr-1">
                                            <USlider
                                                v-model="query.height"
                                                class="w-full"
                                                name="height"
                                                :min="0"
                                                :step="1"
                                                :max="250"
                                                :placeholder="`${$t('common.height')} (cm)`"
                                            />

                                            <div class="inline-flex w-full flex-1 items-center justify-between gap-px">
                                                <span>{{ query.height[0] ?? 0 }}cm</span>
                                                <span>{{ query.height[1] ?? 250 }}cm</span>
                                            </div>
                                        </div>
                                    </UFormField>
                                </div>

                                <div class="flex flex-row gap-2">
                                    <UFormField
                                        v-if="
                                            attr(
                                                'citizens.CitizensService/ListCitizens',
                                                'Properties',
                                                'user.traffic_infraction_points',
                                            ).value
                                        "
                                        class="flex-1"
                                        name="trafficInfractionPoints"
                                        :label="$t('common.traffic_infraction_points', 2)"
                                    >
                                        <UInputNumber
                                            v-model="query.trafficInfractionPoints"
                                            class="w-full"
                                            name="trafficInfractionPoints"
                                            :min="0"
                                            :placeholder="$t('common.traffic_infraction_points')"
                                        />
                                    </UFormField>

                                    <UFormField
                                        v-if="
                                            attr('citizens.CitizensService/ListCitizens', 'Properties', 'user.open_fines').value
                                        "
                                        class="flex-1"
                                        name="openFines"
                                        :label="$t('components.citizens.List.open_fine')"
                                    >
                                        <UInputNumber
                                            v-model="query.openFines"
                                            class="w-full"
                                            name="openFines"
                                            :min="0"
                                            :step="1000"
                                            :max="999_999_999_999"
                                            :step-snapping="false"
                                            :placeholder="`${$t('common.fine')}`"
                                            :format-options="{
                                                style: 'currency',
                                                currency: display.currencyName,
                                                currencyDisplay: 'code',
                                                currencySign: 'accounting',
                                            }"
                                        />
                                    </UFormField>
                                </div>
                            </div>
                        </template>
                    </UCollapsible>
                </UForm>
            </UDashboardToolbar>
        </template>

        <template #body>
            <DataErrorBlock
                v-if="error"
                :title="$t('common.unable_to_load', [$t('common.citizen', 2)])"
                :error="error"
                :retry="refresh"
                wrapper-class="flex-1"
            />

            <UTable
                v-else
                v-model:sorting="query.sorting.columns"
                data-tour="citizens-list"
                class="flex-1"
                :loading="isRequestPending(status)"
                :columns="columns"
                :data="data?.users"
                :empty="$t('common.not_found', [$t('common.citizen', 2)])"
                :sorting-options="{ manualSorting: true }"
                :pagination-options="{ manualPagination: true }"
                sticky
            >
                <template #name-cell="{ row }">
                    <div class="inline-flex items-center gap-1 text-highlighted">
                        <ProfilePictureImg
                            :key="`${row.original.userId}-${row.original.props?.mugshot?.filePath}`"
                            :src="row.original.props?.mugshot?.filePath"
                            :name="`${row.original.firstname} ${row.original.lastname}`"
                            :alt="$t('common.mugshot')"
                            enable-popup
                            size="sm"
                        />

                        <span>{{ row.original.firstname }} {{ row.original.lastname }}</span>
                    </div>
                </template>
            </UTable>
        </template>

        <template #footer>
            <Pagination v-model="query.page" :pagination="data?.pagination" :status="status" :refresh="refresh" />
        </template>
    </UDashboardPanel>
</template>
