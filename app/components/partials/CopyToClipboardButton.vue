<script lang="ts" setup>
import type { ButtonProps } from '@nuxt/ui';

interface Props extends /* @vue-ignore */ ButtonProps {
    value: string | number | (() => string | number);
    showText?: boolean;
}

const props = withDefaults(defineProps<Props>(), {
    showText: false,
});

const attrs = useAttrs();

const buttonProps = computed(() => {
    const { value: _, showText: __, ...propsWithoutClipboardProps } = props;
    const definedButtonProps = Object.fromEntries(
        Object.entries(propsWithoutClipboardProps).filter(([, value]) => value !== undefined),
    );

    return Object.assign(
        {
            trailingIcon: 'i-mdi-clipboard-plus',
            variant: 'outline',
            color: 'neutral',
            size: 'xs',
            label: props.showText ? $t('common.copy') : undefined,
        } satisfies ButtonProps,
        attrs,
        definedButtonProps,
    );
});

const { notifyCopied } = useClipboardNotifications();

async function addToClipboard(): Promise<void> {
    await copyToClipboardWrapper(typeof props.value === 'function' ? props.value().toString() : props.value.toString());

    notifyCopied();
}

defineOptions({
    inheritAttrs: false,
});
</script>

<template>
    <UTooltip :text="$t('components.clipboard.clipboard_button.add')">
        <UButton class="px-1 py-1" v-bind="buttonProps" @click="addToClipboard()" />
    </UTooltip>
</template>
