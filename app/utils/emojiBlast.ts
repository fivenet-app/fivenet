export async function emojiBlast(options: Parameters<typeof import('emoji-blast').emojiBlast>[0]): Promise<void> {
    const { emojiBlast } = await import('emoji-blast');
    emojiBlast(options);
}

export async function emojiBlasts(
    options: Parameters<typeof import('emoji-blast').emojiBlasts>[0],
    shouldStart: () => boolean = () => true,
): Promise<ReturnType<typeof import('emoji-blast').emojiBlasts> | undefined> {
    const { emojiBlasts } = await import('emoji-blast');
    if (!shouldStart()) return;
    return emojiBlasts(options);
}
