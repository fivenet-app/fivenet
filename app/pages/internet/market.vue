<script lang="ts" setup>
useHead({ title: 'CityNet — The Market' });
definePageMeta({ layout: 'citynet', requiresAuth: true });

const listings = [
    ['FOR SALE', 'Sun-faded 1987 sedan', '$1,800', 'Runs great. Door only opens from the inside, which builds character.'],
    [
        'WANTED',
        'Drummer for Monday nights',
        'Pay: tips + fries',
        'We play loud covers at The Noodle House. Bring sticks, a ride, and stamina.',
    ],
    [
        'FREE',
        'Box of mystery cables',
        '$0',
        'Almost certainly useful. Collect from Mission Row before my partner asks questions.',
    ],
    [
        'SERVICES',
        'I fix computers & bad vibes',
        'From $25',
        'Virus removal, screen replacement, emotional support while it restarts.',
    ],
];
</script>

<template>
    <section class="flex flex-col gap-6 md:flex-row md:items-end md:justify-between">
        <div>
            <p class="citynet__kicker">No ratings. No algorithms. Just neighbors.</p>
            <h1 class="citynet__title">The<br /><span class="text-[#0767c9]">market.</span></h1>
        </div>
        <button class="citynet__button w-fit">Post a listing</button>
    </section>
    <section class="mt-8 border-2 border-[#172132] bg-white p-3">
        <label class="sr-only" for="market-search">Search listings</label
        ><input
            id="market-search"
            class="w-full bg-transparent px-2 py-2 text-base outline-none"
            placeholder="Search the Market (try 'boat', 'roommate', or 'absolutely not haunted')"
        />
    </section>
    <section class="mt-7 grid gap-5 md:grid-cols-2">
        <article v-for="listing in listings" :key="listing[1]" class="citynet__panel p-5">
            <div class="flex items-start justify-between gap-4">
                <span class="citynet__pill" :class="listing[0] === 'FREE' ? 'bg-[#0767c9]' : ''">
                    {{ listing[0] }}
                </span>
                <strong class="font-mono text-lg">{{ listing[2] }}</strong>
            </div>
            <h2 class="mt-5 text-2xl font-bold tracking-tight">{{ listing[1] }}</h2>
            <p class="citynet__muted mt-2 leading-relaxed">{{ listing[3] }}</p>
            <button class="mt-5 text-sm font-bold underline decoration-2 underline-offset-4">Reply to listing</button>
        </article>
    </section>
</template>
