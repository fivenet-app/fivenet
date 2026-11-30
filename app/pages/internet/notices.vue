<script lang="ts" setup>
useHead({ title: 'CityNet — Public notices' });
definePageMeta({ layout: 'citynet', requiresAuth: true });

const notices = [
    [
        'Works notice',
        'Hawick Ave. water main repair',
        'Nov 27–Dec 04',
        'The block between Alta and Meteor will have intermittent water service. Coffee shops have been notified.',
    ],
    [
        'Meeting',
        'Open transit board session',
        'Thursday, 6:30 PM',
        'Public comment is welcome. Please keep remarks to three minutes and your karaoke demos to zero.',
    ],
    [
        'Safety',
        'Pier access advisory',
        'Until further notice',
        'South pier walkway remains closed following structural inspections and one very determined pelican.',
    ],
];
</script>

<template>
    <section>
        <p class="citynet__kicker">City hall bulletin board</p>
        <h1 class="citynet__title">Public<br /><span class="text-[#f36936]">notices.</span></h1>
        <p class="citynet__lede">Street closures, meetings, advisories, and the small print that keeps a city moving.</p>
    </section>
    <section class="citynet__panel mt-10">
        <div class="citynet__panel-title">
            <h2>Current notices</h2>
            <span class="citynet__pill">3 active</span>
        </div>
        <div class="divide-y-2 divide-[#172132]">
            <article v-for="notice in notices" :key="notice[1]" class="grid gap-3 p-5 md:grid-cols-[9rem_1fr_auto]">
                <div>
                    <p class="citynet__kicker">{{ notice[0] }}</p>
                    <p class="mt-1 font-mono text-xs">{{ notice[2] }}</p>
                </div>
                <div>
                    <h2 class="text-xl font-bold tracking-tight">{{ notice[1] }}</h2>
                    <p class="citynet__muted mt-1 leading-relaxed">{{ notice[3] }}</p>
                </div>
                <button class="self-start border-2 border-[#172132] bg-white px-3 py-2 text-sm font-bold">Details</button>
            </article>
        </div>
    </section>
    <p class="citynet__muted mt-8 font-mono text-xs">Notice archive is currently in a filing cabinet labelled “archive.”</p>
</template>
