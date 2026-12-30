<script lang="ts" setup>
import type { AlertProps } from '@nuxt/ui';
import type { HTMLAttributes } from 'vue';
import type { Error as CommonError } from '~~/gen/ts/resources/common/error';

const props = withDefaults(
    defineProps<{
        title?: AlertProps['title'];
        message?: AlertProps['description'];
        error?: Error;
        retry?: () => Promise<unknown>;
        retryMessage?: string;
        close?: () => void;
        wrapperClass?: HTMLAttributes['class'];
    }>(),
    {
        title: undefined,
        message: undefined,
        error: undefined,
        retry: undefined,
        retryMessage: undefined,
        close: undefined,
        wrapperClass: undefined,
    },
);

const err = computed<CommonError | undefined>({
    get() {
        return props.error ? parseError(props.error) : undefined;
    },
    set() {
        // noop
    },
});

const disabled = ref<boolean>(true);

const { start } = useTimeoutFn(() => (disabled.value = false), 1250);

defineOptions({
    inheritAttrs: false,
});
</script>

<template>
    <div class="p-2" :class="wrapperClass">
        <UAlert
            class="relative w-full min-w-50"
            color="error"
            icon="i-mdi-close-circle"
            :title="
                err?.title
                    ? $t(err.title.key, err.title.parameters)
                    : (title ?? $t('components.partials.data_error_block.default_title'))
            "
            :description="
                err?.content
                    ? $t(err.content.key, err.content.parameters)
                    : (message ?? $t('components.partials.data_error_block.default_message'))
            "
            :actions="
                retry !== undefined
                    ? [
                          {
                              variant: 'solid',
                              color: 'neutral',
                              icon: 'i-mdi-refresh',
                              label: retryMessage ?? $t('common.retry'),
                              disabled: disabled,
                              onClick: async () => {
                                  start();
                                  retry && retry();
                              },
                          },
                      ]
                    : []
            "
            :close-button="
                close !== undefined
                    ? {
                          icon: 'i-mdi-window-close',
                          color: 'neutral',
                          variant: 'link',
                      }
                    : undefined
            "
            v-bind="$attrs"
            @close="close?.()"
        />
    </div>
</template>
