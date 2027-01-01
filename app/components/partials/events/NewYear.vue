<script lang="ts" setup>
import { useDocumentVisibility, useIntervalFn, usePreferredReducedMotion, useTimeoutFn } from '@vueuse/core';

const { t } = useI18n();

const toast = useToast();

const visibility = useDocumentVisibility();
const reducedMotion = usePreferredReducedMotion();

const storageKey = 'fivenet-new-year-dismissed';
const toastId = 'new-year-greeting';

let showing = false;

let cancelBlast: (() => void) | undefined;

const { start: startBlastTimeout } = useTimeoutFn(() => cancelBlast?.(), 5_000, { immediate: false });
const { resume: startGreetingInterval } = useIntervalFn(updateGreeting, 60 * 1_000, { immediate: false });

function updateGreeting(): void {
    const now = new Date();
    const inNewYear = now.getMonth() === 0 && now.getDate() === 1;

    if (!inNewYear) {
        if (showing) {
            showing = false;
            toast.remove(toastId);
        }
        return;
    }
    if (visibility.value !== 'visible' || showing || localStorage.getItem(storageKey) === String(now.getFullYear())) return;

    showing = true;
    const year = String(now.getFullYear());
    toast.add({
        id: toastId,
        title: t('events.new_year'),
        icon: 'i-mdi-party-popper',
        duration: 15_000,
        'onUpdate:open': (open) => {
            if (!open && showing) {
                localStorage.setItem(storageKey, year);
                showing = false;
            }
        },
    });

    if (reducedMotion.value !== 'reduce') {
        void emojiBlasts({ emojis: ['🎉', '🎊', '🥳', '✨'] }, () => showing && reducedMotion.value !== 'reduce').then(
            (blast) => {
                if (!blast) return;
                if (!showing || reducedMotion.value === 'reduce') {
                    blast.cancel();
                    return;
                }
                cancelBlast = blast.cancel;
                startBlastTimeout();
            },
        );
    }
}

onMounted(() => {
    updateGreeting();
    startGreetingInterval();
});

watch(visibility, (state) => {
    if (state === 'visible') updateGreeting();
});

watch(reducedMotion, (preference) => {
    if (preference === 'reduce') cancelBlast?.();
});

onBeforeUnmount(() => {
    cancelBlast?.();
    if (showing) {
        showing = false;
        toast.remove(toastId);
    }
});
</script>

<template>
    <div />
</template>
