<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import { NuxtImg } from '#components';
import type { AvatarProps } from '@nuxt/ui';
import { useSettingsStore } from '~/stores/settings';

const props = withDefaults(
    defineProps<{
        src?: string;
        alt?: string;
        text?: string;
        size?: AvatarProps['size'];
        noBlur?: boolean;
        enablePopup?: boolean;
        disableBlurToggle?: boolean;
        rounded?: boolean;
        imgClass?: HTMLAttributes['class'];
        srcFallback?: boolean;
    }>(),
    {
        src: undefined,
        alt: '',
        text: '',
        size: 'lg',
        noBlur: undefined,
        enablePopup: false,
        disableBlurToggle: false,
        rounded: false,
        imgClass: '',
        srcFallback: false,
    },
);

const settingsStore = useSettingsStore();
const { streamerMode } = storeToRefs(settingsStore);

const visible = ref(props.noBlur || !streamerMode.value);

function toggleBlur(): void {
    if (props.disableBlurToggle || !streamerMode.value) return;

    if ((streamerMode.value && props.noBlur === undefined) || props.noBlur === false) {
        visible.value = !visible.value;
    }
}

const src = useImageURL(props.src, !props.srcFallback ? undefined : brokenImageURL);
</script>

<template>
    <UPopover class="p-0">
        <UButton
            variant="link"
            :disabled="!src || !enablePopup"
            :style="$attrs.style"
            :ui="{
                base:
                    !src || !enablePopup
                        ? 'disabled:cursor-default disabled:opacity-100 aria-disabled:opacity-100'
                        : 'cursor-pointer',
            }"
        >
            <UAvatar
                :class="[visible ? '' : 'blur', imgClass]"
                :size="size"
                :src="src"
                :alt="alt"
                :text="text"
                :ui="{ root: rounded ? 'rounded-full' : 'rounded-sm' }"
                v-bind="$attrs"
            />
        </UButton>

        <template #content>
            <div class="p-4">
                <NuxtImg
                    class="h-96 max-w-full min-w-[200px] object-contain"
                    :class="[visible ? '' : 'blur', rounded && 'rounded-md']"
                    :src="src"
                    :alt="alt"
                    loading="lazy"
                    @click="toggleBlur()"
                />
            </div>
        </template>
    </UPopover>
</template>
