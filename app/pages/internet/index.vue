<script lang="ts" setup>
useHead({ title: 'CityNet — Your City, Online' });
definePageMeta({ layout: 'citynet', requiresAuth: true });

const stories = [
    {
        tag: 'City hall',
        title: 'The east-side promenade is getting a second chance',
        text: 'Construction begins Monday. Expect a new bike lane, more shade, and fewer mysterious puddles.',
    },
    {
        tag: 'Community',
        title: 'Found: one parrot with a taste for talk radio',
        text: 'Mango is green, loud, and reportedly answers to “senator.” Last seen near Vespucci Canal.',
    },
    {
        tag: 'Weekend',
        title: 'Night market returns to Hawick Avenue',
        text: 'Vinyl, noodles, repair booths, and an aggressively competitive pie contest from 6 PM.',
    },
];
</script>

<template>
    <section class="grid gap-7 lg:grid-cols-[1.45fr_.8fr] lg:items-end">
        <div>
            <p class="citynet__kicker">A public service of your municipal network</p>
            <h1 class="citynet__title">Good morning,<br /><span class="text-[#0767c9]">Los Santos.</span></h1>
            <p class="citynet__lede">
                The useful, odd, and occasionally urgent things happening around town. No account required. No promises either.
            </p>
        </div>
        <div class="citynet__panel p-5">
            <p class="citynet__kicker">Today’s civic pulse</p>
            <p class="mt-2 text-3xl font-bold tracking-tight">14,203 people<br />are online.</p>
            <p class="citynet__muted mt-3 text-sm">Most searched: “parking”, “lost dog”, “why is the bridge closed?”</p>
        </div>
    </section>
    <section class="mt-10 grid gap-6 lg:grid-cols-[1.45fr_.8fr]">
        <div class="citynet__panel">
            <div class="citynet__panel-title">
                <h2>Top stories</h2>
                <span class="citynet__pill">Updated just now</span>
            </div>
            <div class="divide-y-2 divide-[#172132]">
                <article v-for="story in stories" :key="story.title" class="p-5">
                    <p class="citynet__kicker">{{ story.tag }}</p>
                    <h3 class="mt-1 text-xl font-bold tracking-tight">{{ story.title }}</h3>
                    <p class="citynet__muted mt-2 leading-relaxed">{{ story.text }}</p>
                </article>
            </div>
        </div>
        <aside class="space-y-6">
            <div class="citynet__panel p-5">
                <p class="citynet__kicker">Need something?</p>
                <h2 class="mt-1 text-2xl font-bold tracking-tight">Start where your neighbors do.</h2>
                <div class="mt-5 grid gap-3">
                    <NuxtLink class="citynet__button" to="/internet/notices">Browse public notices</NuxtLink
                    ><NuxtLink class="citynet__button bg-[#0767c9]" to="/internet/market">Visit the Market</NuxtLink>
                </div>
            </div>
            <div class="border-2 border-dashed border-[#172132] bg-white/50 p-5">
                <p class="citynet__kicker">Did you know?</p>
                <p class="mt-2 text-sm leading-relaxed">
                    CityNet is available at 43 public terminals, including two that are currently “being looked at.”
                </p>
            </div>
        </aside>
    </section>
</template>
