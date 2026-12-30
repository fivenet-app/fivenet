<script lang="ts" setup>
import type { ExamResponses } from '~~/gen/ts/resources/qualifications/exam/exam';
import ExamViewQuestion from './ExamViewQuestion.vue';

withDefaults(
    defineProps<{
        responses?: ExamResponses;
        showFlags?: boolean;
    }>(),
    {
        responses: undefined,
        showFlags: true,
    },
);
</script>

<template>
    <div class="mx-auto w-full max-w-(--ui-container)">
        <div class="flex flex-col gap-4">
            <ExamViewQuestion
                v-for="(question, idx) in responses?.responses"
                :key="question.questionId"
                v-model="responses!.responses[idx]"
                disabled
                :show-flag="showFlags"
            >
                <template #question-after="{ disabled }">
                    <slot name="question-after" :question="{ question }" :disabled="disabled" />
                </template>

                <template #question-below="{ disabled }">
                    <slot name="question-below" :question="{ question }" :disabled="disabled" />
                </template>
            </ExamViewQuestion>
        </div>
    </div>
</template>
