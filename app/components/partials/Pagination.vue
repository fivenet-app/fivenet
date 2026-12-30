<!-- eslint-disable vue/multi-word-component-names -->
<script lang="ts" setup>
import type { AsyncDataRequestStatus } from '#app';
import type { PaginationResponse } from '~~/gen/ts/resources/common/database/database';
import RefreshButton from './RefreshButton.vue';

const props = withDefaults(
    defineProps<{
        pagination?: PaginationResponse | undefined | null;
        disableBorder?: boolean;
        refresh?: (() => Promise<void>) | (() => Promise<unknown>);
        status?: AsyncDataRequestStatus;
        hideText?: boolean;
        hideButtons?: boolean;
        hideRefresh?: boolean;
        compact?: boolean;
        disabled?: boolean;
    }>(),
    {
        pagination: undefined,
        disableBorder: false,
        refresh: undefined,
        status: 'pending',
        hideText: false,
        hideButtons: false,
        hideRefresh: false,
        compact: false,
        disabled: false,
    },
);

const currentPage = defineModel<number>({ default: 0 });

const total = computed(() => props.pagination?.totalCount ?? 0);
const pageSize = computed(() => props.pagination?.pageSize ?? 10);

const totalPages = computed(() => Math.ceil(total.value / pageSize.value));

const loadingState = ref<boolean>(false);
watch(
    () => props.status,
    () => {
        if (isRequestPending(props.status)) loadingState.value = true;
    },
);
watchDebounced(
    () => props.status,
    () => {
        if (!isRequestPending(props.status)) loadingState.value = false;
    },
    {
        debounce: 750,
        maxWait: 1250,
    },
);

const isInfinite = computed(() => props.pagination && props.pagination.totalCount === -1);
const canGoFirstOrPrev = computed(() => currentPage.value > 1);
const canGoLastOrNext = computed(
    () =>
        (props.pagination &&
            props.pagination.totalCount === -1 &&
            props.pagination?.offset + props.pagination?.pageSize <= props.pagination?.end) ||
        currentPage.value < totalPages.value,
);

function onClickPrev() {
    if (props.disabled || !canGoFirstOrPrev.value) return;

    currentPage.value--;
}

function onClickNext() {
    if (props.disabled || !canGoLastOrNext.value) return;

    currentPage.value++;
}
</script>

<template>
    <div class="@container/pagination" :class="compact ? 'min-h-[45px]' : 'min-h-[30px]'">
        <div
            class="flex justify-between gap-1 text-muted @md/pagination:flex-row @md/pagination:items-center"
            :class="[
                !disableBorder ? 'border-t border-neutral-200 dark:border-neutral-700' : '',
                compact ? 'px-1 py-1.5' : 'px-3 py-1.5',
            ]"
        >
            <div v-if="!hideText" class="flex flex-col items-center gap-2">
                <I18nT
                    v-if="!isInfinite"
                    class="hidden truncate text-sm @md/pagination:block"
                    keypath="components.partials.table_pagination.page_count_with_total"
                    tag="p"
                >
                    <template #current>
                        <span class="font-medium text-white">
                            {{ currentPage }}
                        </span>
                    </template>

                    <template #total>
                        <span class="font-medium text-white">
                            {{ total === -1 ? '∞' : total }}
                        </span>
                    </template>

                    <template #maxPage>
                        <span class="font-medium text-white">
                            {{ totalPages === 0 ? 1 : totalPages }}
                        </span>
                    </template>

                    <template #size>
                        <span class="font-medium text-white">
                            {{ pageSize }}
                        </span>
                    </template>
                </I18nT>

                <I18nT
                    v-else
                    class="hidden truncate text-sm @md/pagination:block"
                    keypath="components.partials.table_pagination.page_count"
                    tag="p"
                >
                    <template #current>
                        <span class="font-medium text-white">
                            {{ currentPage }}
                        </span>
                    </template>

                    <template #size>
                        <span class="font-medium text-white">
                            {{ pageSize }}
                        </span>
                    </template>
                </I18nT>
            </div>
            <div v-else></div>

            <RefreshButton
                v-if="refresh && !hideRefresh"
                :disabled="disabled || loadingState || isRequestPending(status)"
                :loading="loadingState || isRequestPending(status)"
                label-class="hidden @md/pagination:block"
                @click="() => refresh?.()"
            />

            <template v-if="!hideButtons">
                <UPagination
                    v-if="!isInfinite"
                    v-model:page="currentPage"
                    :items-per-page="pagination?.pageSize ?? 0"
                    :total="pagination?.totalCount ?? 0"
                    :disabled="disabled"
                    active-variant="subtle"
                />
                <UFieldGroup v-else>
                    <UButton
                        color="neutral"
                        variant="outline"
                        icon="i-mdi-chevron-left"
                        :disabled="disabled || !canGoFirstOrPrev || isRequestPending(status)"
                        @click="onClickPrev"
                    />

                    <UButton :label="currentPage.toString()" color="primary" variant="outline" :disabled="disabled" />

                    <UButton
                        color="neutral"
                        variant="outline"
                        :disabled="disabled || !canGoLastOrNext || isRequestPending(status)"
                        icon="i-mdi-chevron-right"
                        @click="onClickNext"
                    />
                </UFieldGroup>
            </template>
            <div v-else></div>

            <slot />
        </div>
    </div>
</template>
