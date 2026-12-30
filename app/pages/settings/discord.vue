<script lang="ts" setup>
import JobProps from '~/components/settings/JobProps.vue';

useHead({ title: 'common.discord' });
definePageMeta({
    title: 'common.discord',
    requiresAuth: true,
    permission: 'settings.SettingsService/GetJobDiscordSettings',
});
</script>

<template>
    <JobProps discord />
</template>
