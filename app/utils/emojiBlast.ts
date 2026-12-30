export async function emojiBlast(options: Parameters<typeof import('emoji-blast').emojiBlast>[0]): Promise<void> {
    const { emojiBlast } = await import('emoji-blast');
    emojiBlast(options);
}
