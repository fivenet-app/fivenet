<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import type { RoutesNamedLocations } from '@typed-router';

const { discord, links } = useAppConfig();

const settingsStore = useSettingsStore();
const { eventsShowSnowflakes } = storeToRefs(settingsStore);
const { startGuide } = useHelpGuides();

type Hint = {
    key: string;
    label?: string;
    keyboard?: boolean;
    external?: boolean;
    to?: RoutesNamedLocations | string;
    guide?: string;
    hide?: boolean;
    icon?: string;
    buttonClass?: HTMLAttributes['class'];
};

const hints = computed(() =>
    shuffleArray(
        [
            {
                key: 'commandpalette',
                keyboard: true,
            },
            {
                key: 'startpage',
                to: '/user-settings#user-settings-startpage',
                icon: 'i-mdi-cog',
            },
            {
                key: 'overview_quick_access',
                guide: 'overview-quick-access',
                icon: 'i-mdi-pin',
            },
            {
                key: 'sociallogin_discord',
                to: '/auth/account-info/oauth2',
                hide: discord.botEnabled,
                icon: 'i-simple-icons-discord',
            },
            {
                key: 'toggle_event_effect',
                to: '/user-settings',
                hide: !eventsShowSnowflakes.value,
            },
            {
                key: 'notification_sounds',
                to: '/user-settings/notifications#user-settings-notification-volume',
                icon: 'i-mdi-notification-settings',
            },
            {
                key: 'discord_feedback',
                to: links.discord,
                external: true,
                icon: 'i-simple-icons-discord',
                buttonClass:
                    'border-[#5865f2] bg-[#5865f2] text-white ring-[#5865f2]/50 hover:bg-[#5865f2]/70 focus:ring-[#5865f2]/50',
            },
        ].flatMap((h) => (!h.hide ? [h] : [])) as Hint[],
    ),
);

function startHintGuide(guide?: string): void {
    if (guide) void startGuide(guide);
}
</script>

<template>
    <UPageCard
        icon="i-mdi-information-outline"
        :title="$t('components.hints.start_text')"
        :ui="{
            wrapper: 'flex-row gap-2',
            body: 'p-0 sm:p-0',
            root: 'block',
            title: 'text-sm',
            container: 'gap-y-2',
        }"
        variant="subtle"
        v-bind="$attrs"
    >
        <UCarousel
            v-slot="{ item: hint }"
            class="mb-4"
            :items="hints"
            dots
            loop
            :autoplay="{ delay: 7500 }"
            :ui="{ dots: '-bottom-6' }"
        >
            <div class="box-border w-full min-w-0">
                <div class="flex min-w-0 flex-wrap items-center gap-3 overflow-hidden">
                    <p class="min-w-0 flex-1 text-sm [overflow-wrap:anywhere] break-words hyphens-auto whitespace-normal">
                        {{ $t(`components.hints.${hint.key}.content`) }}
                    </p>

                    <div v-if="hint.keyboard || hint.to || hint.guide" class="shrink-0">
                        <UKbd v-if="hint.keyboard" size="md" :value="$t(`components.hints.${hint.key}.keyboard`)" />
                        <UButton
                            v-else-if="hint.to"
                            :class="hint.buttonClass"
                            size="sm"
                            :to="hint.to"
                            :external="hint.external"
                            :label="hint.label ?? $t('components.hints.click_me')"
                            :icon="hint.icon"
                        />
                        <UButton
                            v-else-if="hint.guide"
                            :class="hint.buttonClass"
                            size="sm"
                            :label="hint.label ?? $t('components.hints.click_me')"
                            :icon="hint.icon"
                            @click="startHintGuide(hint.guide)"
                        />
                    </div>
                </div>
            </div>
        </UCarousel>
    </UPageCard>
</template>
