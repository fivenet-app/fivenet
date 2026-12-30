<script lang="ts" setup>
import type { AlertProps } from '@nuxt/ui';
import type { HTMLAttributes } from 'vue';

withDefaults(
    defineProps<{
        message: NonNullable<AlertProps['title']>;
        paused?: boolean;
        wrapperClass?: HTMLAttributes['class'];
    }>(),
    {
        paused: false,
        wrapperClass: undefined,
    },
);

defineOptions({
    inheritAttrs: false,
});
</script>

<template>
    <div class="p-2" :class="wrapperClass">
        <UAlert
            :title="message"
            variant="subtle"
            block
            :icon="paused ? 'i-mdi-pause' : 'i-mdi-refresh'"
            :ui="{ icon: paused ? '' : 'animate-spin' }"
            v-bind="$attrs"
        />
    </div>
</template>
