import { describe, expect, it } from 'vitest';
import { type Dispatch, StatusDispatch } from '~~/gen/ts/resources/centrum/dispatches/dispatches';
import { getSelectableDispatchIds } from './helpers';

describe('getSelectableDispatchIds', () => {
    it('does not submit an expired selection when another offer remains pending', () => {
        const dispatches = new Map<number, Dispatch>([
            [1, { id: 1 } as Dispatch],
            [2, { id: 2 } as Dispatch],
        ]);
        expect(getSelectableDispatchIds([1, 2], dispatches, [2], false)).toEqual([2]);
        expect(getSelectableDispatchIds([1], dispatches, [2], false)).toEqual([]);
    });

    it('allows active self-assignment in simplified mode but excludes finished dispatches', () => {
        const dispatches = new Map<number, Dispatch>([
            [1, { id: 1 } as Dispatch],
            [2, { id: 2, status: { status: StatusDispatch.COMPLETED } } as Dispatch],
            [3, { id: 3, status: { status: StatusDispatch.DELETED } } as Dispatch],
        ]);
        expect(getSelectableDispatchIds([1, 2, 3, 4], dispatches, [], true)).toEqual([1]);
    });
});
