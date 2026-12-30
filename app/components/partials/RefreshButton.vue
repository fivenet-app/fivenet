<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import type { ButtonProps } from '@nuxt/ui';

interface Props extends /* @vue-ignore */ ButtonProps {
    labelClass?: HTMLAttributes['class'];
    iconOnly?: boolean;
}

defineProps<Props>();

defineOptions({
    inheritAttrs: false,
});
</script>

<template>
    <UTooltip :text="$t('common.refresh')">
        <UButton color="gray" variant="link" icon="i-mdi-refresh" v-bind="$attrs">
            <span v-if="!iconOnly" :class="labelClass ? labelClass : 'hidden truncate md:block'">
                {{ $t('common.refresh') }}
            </span>
        </UButton>
    </UTooltip>
</template>
