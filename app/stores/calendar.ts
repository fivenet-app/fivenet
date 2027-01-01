import type { RpcOptions } from '@protobuf-ts/runtime-rpc';
import { defineStore } from 'pinia';
import { checkCalendarAccess } from '~/components/calendar/helpers';
import { getCalendarCalendarClient, getCalendarEntriesClient } from '~~/gen/ts/clients';
import { AccessLevel } from '~~/gen/ts/resources/calendar/access/access';
import type { Calendar } from '~~/gen/ts/resources/calendar/calendar';
import type { CalendarEntry } from '~~/gen/ts/resources/calendar/entries/entries';
import type {
    CreateCalendarResponse,
    GetCalendarRequest,
    GetCalendarResponse,
    ListCalendarsRequest,
    ListCalendarsResponse,
    UpdateCalendarResponse,
} from '~~/gen/ts/services/calendar/calendar';
import type {
    CreateOrUpdateCalendarEntryResponse,
    GetCalendarEntryRequest,
    ListCalendarEntriesRequest,
    ListCalendarEntriesResponse,
    ListCalendarEntryRSVPRequest,
    ListCalendarEntryRSVPResponse,
    RSVPCalendarEntryRequest,
    RSVPCalendarEntryResponse,
} from '~~/gen/ts/services/calendar/entries';

export const useCalendarStore = defineStore(
    'calendar',
    () => {
        /**
         * List of active calendar IDs selected by the user.
         */
        const activeCalendarIds = ref<number[]>([]);

        /**
         * Current calendar view mode (month, week, summary).
         */
        const view = ref<'month' | 'week' | 'summary'>('month');

        /**
         * Current date context for calendar display.
         */
        const currentDate = ref({
            year: new Date().getFullYear(),
            month: new Date().getMonth() + 1,
        });

        /**
         * List of loaded calendars.
         */
        const calendars = ref<Calendar[]>([]);

        /**
         * List of loaded calendar entries/events.
         */
        const entries = ref<CalendarEntry[]>([]);

        /**
         * Retrieves a calendar by its request parameters.
         * @param {GetCalendarRequest} req - The request parameters to fetch the calendar.
         * @returns {Promise<GetCalendarResponse>} A promise that resolves with the calendar response.
         */
        const getCalendar = async (req: GetCalendarRequest, options?: RpcOptions): Promise<GetCalendarResponse> => {
            const calendarCalendarClient = await getCalendarCalendarClient();

            const call = calendarCalendarClient.getCalendar(req, options);
            const { response } = await call;

            if (response.calendar) {
                const idx = calendars.value.findIndex((c) => c.id === response.calendar!.id);
                if (idx > -1) {
                    calendars.value[idx] = response.calendar;
                } else {
                    calendars.value.push(response.calendar);
                }
            }

            return response;
        };

        /**
         * Lists calendars based on the provided request parameters.
         * @param {ListCalendarsRequest} req - The request parameters to list calendars.
         * @returns {Promise<ListCalendarsResponse>} A promise that resolves with the list of calendars.
         */
        const listCalendars = async (req: ListCalendarsRequest, options?: RpcOptions): Promise<ListCalendarsResponse> => {
            const calendarCalendarClient = await getCalendarCalendarClient();

            try {
                const call = calendarCalendarClient.listCalendars(req, options);
                const { response } = await call;

                // Only "register" calendars in list when they are accessible by the user
                if (!req.onlyPublic) {
                    if (response.calendars.length === 0) {
                        calendars.value.length = 0;
                    } else {
                        const nextActiveIds = new Set(
                            activeCalendarIds.value.length > 0 ? activeCalendarIds.value : response.calendars.map((c) => c.id),
                        );
                        const foundCalendars: number[] = [];
                        response.calendars.forEach((calendar) => {
                            const idx = calendars.value.findIndex((c) => c.id === calendar!.id);
                            if (idx > -1) {
                                calendars.value[idx] = calendar;
                            } else {
                                calendars.value.push(calendar);
                            }
                            foundCalendars.push(calendar.id);
                        });

                        activeCalendarIds.value = Array.from(nextActiveIds).filter((id) => foundCalendars.includes(id));

                        // Remove non-accessible calendars (ignore public ones) and their entries from our list
                        calendars.value = calendars.value.filter((calendar): boolean => {
                            if (!calendar.public) {
                                return true;
                            }

                            if (foundCalendars.find((c) => c === calendar.id)) {
                                return true;
                            }

                            entries.value = entries.value.filter((entry) => entry.calendarId !== calendar.id);

                            return false;
                        });
                    }
                }

                return response;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Creates or updates a calendar.
         * @param {Calendar} calendarParam - The calendar object to create or update.
         * @returns {Promise<CreateCalendarResponse | UpdateCalendarResponse>} A promise that resolves with the response of the operation.
         */
        const createOrUpdateCalendar = async (
            calendarParam: Calendar,
        ): Promise<CreateCalendarResponse | UpdateCalendarResponse> => {
            const calendarCalendarClient = await getCalendarCalendarClient();

            let call;
            if (calendarParam.id === 0) {
                call = calendarCalendarClient.createCalendar({
                    calendar: calendarParam,
                });
            } else {
                call = calendarCalendarClient.updateCalendar({
                    calendar: calendarParam,
                });
            }
            const { response } = await call;

            if (response.calendar) {
                const idx = calendars.value.findIndex((c) => c.id === response.calendar!.id);
                if (idx > -1) {
                    calendars.value[idx] = response.calendar;
                } else {
                    calendars.value.push(response.calendar);
                }

                if (!activeCalendarIds.value.includes(response.calendar.id)) {
                    activeCalendarIds.value.push(response.calendar.id);
                }
            }

            return response;
        };

        /**
         * Deletes a calendar by its ID.
         * @param {number} id - The ID of the calendar to delete.
         * @returns {Promise<void>} A promise that resolves when the calendar is deleted.
         */
        const deleteCalendar = async (id: number): Promise<void> => {
            const calendarCalendarClient = await getCalendarCalendarClient();

            try {
                const call = calendarCalendarClient.deleteCalendar({
                    calendarId: id,
                });
                await call;

                const idx = calendars.value.findIndex((c) => c.id === id);
                if (idx > -1) {
                    calendars.value.splice(idx, 1);
                }
                activeCalendarIds.value = activeCalendarIds.value.filter((calendarId) => calendarId !== id);
                entries.value = entries.value.filter((entry) => entry.calendarId !== id);
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        // Calendar Entry Methods
        /**
         * Retrieves a calendar entry by its request parameters.
         * @param {GetCalendarEntryRequest} req - The request parameters to fetch the calendar entry.
         * @returns {Promise<CalendarEntry | undefined>} A promise that resolves with the calendar entry.
         */
        const getCalendarEntry = async (
            req: GetCalendarEntryRequest,
            options?: RpcOptions,
        ): Promise<CalendarEntry | undefined> => {
            const calendarEntriesClient = await getCalendarEntriesClient();

            const call = calendarEntriesClient.getCalendarEntry(req, options);
            const { response } = await call;

            return response.entry;
        };

        /**
         * Lists calendar entries based on the provided request parameters.
         * @param {ListCalendarEntriesRequest} [req] - The request parameters to list calendar entries. Defaults to the current active calendar IDs and date context.
         * @returns {Promise<ListCalendarEntriesResponse>} A promise that resolves with the list of calendar entries.
         */
        const listCalendarEntries = async (req?: ListCalendarEntriesRequest): Promise<ListCalendarEntriesResponse> => {
            if (!req) {
                req = {
                    calendarIds: activeCalendarIds.value,
                    year: currentDate.value.year,
                    month: currentDate.value.month,
                };
            }
            const calendarEntriesClient = await getCalendarEntriesClient();

            try {
                const call = calendarEntriesClient.listCalendarEntries(req);
                const { response } = await call;
                entries.value = response.entries;

                return response;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Creates or updates a calendar entry.
         * @param {CalendarEntry} entryParam - The calendar entry object to create or update.
         * @param {number[]} [users] - The list of user IDs associated with the entry.
         * @returns {Promise<CreateOrUpdateCalendarEntryResponse>} A promise that resolves with the response of the operation.
         */
        const createOrUpdateCalendarEntry = async (
            entryParam: CalendarEntry,
            users?: number[],
        ): Promise<CreateOrUpdateCalendarEntryResponse> => {
            const calendarEntriesClient = await getCalendarEntriesClient();

            const call = calendarEntriesClient.createOrUpdateCalendarEntry({
                entry: entryParam,
                userIds: users || [],
            });
            const { response } = await call;

            await listCalendarEntries();

            return response;
        };

        /**
         * Deletes a calendar entry by its ID.
         * @param {number} entryId - The ID of the calendar entry to delete.
         * @returns {Promise<void>} A promise that resolves when the calendar entry is deleted.
         */
        const deleteCalendarEntry = async (entryId: number): Promise<void> => {
            const calendarEntriesClient = await getCalendarEntriesClient();

            try {
                const call = calendarEntriesClient.deleteCalendarEntry({
                    entryId: entryId,
                });
                await call;
                await listCalendarEntries();
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        // RSVP Methods
        /**
         * Lists RSVP responses for a calendar entry.
         * @param {ListCalendarEntryRSVPRequest} req - The request parameters to list RSVP responses.
         * @returns {Promise<ListCalendarEntryRSVPResponse>} A promise that resolves with the RSVP responses.
         */
        const listCalendarEntryRSVP = async (
            req: ListCalendarEntryRSVPRequest,
            options?: RpcOptions,
        ): Promise<ListCalendarEntryRSVPResponse> => {
            const calendarEntriesClient = await getCalendarEntriesClient();

            try {
                const call = calendarEntriesClient.listCalendarEntryRSVP(req, options);
                const { response } = await call;

                return response;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Sends an RSVP response for a calendar entry.
         * @param {RSVPCalendarEntryRequest} req - The request parameters to send the RSVP response.
         * @returns {Promise<RSVPCalendarEntryResponse>} A promise that resolves with the RSVP response.
         */
        const rsvpCalendarEntry = async (req: RSVPCalendarEntryRequest): Promise<RSVPCalendarEntryResponse> => {
            const calendarEntriesClient = await getCalendarEntriesClient();

            try {
                const call = calendarEntriesClient.rSVPCalendarEntry(req);
                const { response } = await call;
                await listCalendarEntries();

                return response;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Checks if the user has a private calendar.
         * @returns {boolean} True if the user has a private calendar, false otherwise.
         */
        const hasPrivateCalendar = computed(() => {
            const { activeChar } = useAuth();
            return !!calendars.value.find((c) => c.job === undefined && c.creatorId === activeChar.value?.userId);
        });

        /**
         * Checks if the user has edit access to any calendar.
         * @returns {boolean} True if the user has edit access, false otherwise.
         */
        const hasEditAccessToCalendar = computed(() => {
            return !!calendars.value.find((c) =>
                checkCalendarAccess(c.access, c.creator, AccessLevel.EDIT, c.job, c.creatorJob),
            );
        });

        return {
            activeCalendarIds,
            view,
            currentDate,
            calendars,
            entries,

            getCalendar,
            listCalendars,
            createOrUpdateCalendar,
            deleteCalendar,
            getCalendarEntry,
            listCalendarEntries,
            createOrUpdateCalendarEntry,
            deleteCalendarEntry,
            listCalendarEntryRSVP,
            rsvpCalendarEntry,

            hasPrivateCalendar,
            hasEditAccessToCalendar,
        };
    },
    {
        persist: {
            pick: ['activeCalendarIds', 'view'],
        },
    },
);

if (import.meta.hot) {
    import.meta.hot.accept(acceptHMRUpdate(useCalendarStore, import.meta.hot));
}
