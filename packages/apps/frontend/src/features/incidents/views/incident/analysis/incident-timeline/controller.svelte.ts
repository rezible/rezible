import { mount, onMount, tick, unmount } from "svelte";
import {
	Timeline,
	type DataGroup,
	type DataItemCollectionType,
	type TimelineItem,
	type TimelineOptions,
} from "vis-timeline";
import { DataSet } from "vis-data";

import { createQuery } from "@tanstack/svelte-query";

import { Context, watch } from "runed";

import { listIncidentMilestonesOptions, type Incident, type IncidentMilestone } from "$lib/api";
import { milestoneLabels, milestonePhaseTones } from "$features/incidents/lib/status";
import { useIncidentView } from "$features/incidents/views/incident";
import { useIncidentAnalysis } from "../controller.svelte";

import IncidentTimelineEventItemContent, {
	type Props as TimelineEventComponentProps,
} from "./IncidentTimelineEventItemContent.svelte";
import IncidentTimelineMilestoneItemContent, {
	type Props as TimelineMilestoneComponentProps,
} from "./IncidentTimelineMilestoneItemContent.svelte";
import { SvelteSet } from "svelte/reactivity";
import { systemAnalysisEntryToTimelineEntry, type TimelineAnalysisEntry } from "./entry-model";
import { useSystemAnalysisController } from "$features/system";

const IncidentGroup = "incident";
const EventsGroup = "events";
const MilestonesGroup = "milestones";

type TimelineSelectEvent = {
	items: string[];
};

type TimelineRangeChangeEvent = {
	start: Date;
	end: Date;
};

export type TimelineRange = {
	start: number;
	end: number;
};

const OneHour = 1000 * 60 * 60;

const flushItemsAndRedrawTimeline = (i: DataSet<TimelineItem>, tl?: Timeline) => {
	tick().then(() => {
		i.flush?.();
		tl?.redraw();
	});
};

class TimelineEventElement {
	props: TimelineEventComponentProps;
	ref = document.createElement("div");
	component: ReturnType<typeof mount> | undefined;

	constructor(event: TimelineAnalysisEntry, onSelect: TimelineEventComponentProps["onSelect"]) {
		this.props = $state({ event, selected: false, onSelect });
		this.ref.setAttribute("event-id", $state.snapshot(event.id));
		this.ref.tabIndex = -1;
		this.props.event = event;
		tick().then(() => {
			this.component = mount(IncidentTimelineEventItemContent, { target: this.ref, props: this.props });
		});
	}

	unmount() {
		if (this.component) unmount(this.component);
		this.ref.remove();
	}
}

const createTimelineEventItem = (e: TimelineAnalysisEntry, ref: HTMLElement): TimelineItem => {
	return {
		id: e.id,
		start: new Date(e.attributes.timestamp),
		type: "box",
		group: EventsGroup,
		content: ref,
	};
};

const isEventItem = (item: TimelineItem) => {
	return item.group === EventsGroup;
};

const getMilestoneIds = (id: string) => {
	return [id + "_bg", id + "_box"];
};

// Each band is labelled and coloured by the phase its milestone starts.
const createMilestoneTimelineItems = (el: TimelineMilestoneElement, ms: IncidentMilestone, endTime: Date) => {
	const start = new Date(ms.attributes.timestamp);
	const kind = ms.attributes.kind;
	const label = milestoneLabels[kind] ?? "Milestone";

	const [bgId, boxId] = getMilestoneIds(ms.id);

	const bgItem: TimelineItem = {
		id: bgId,
		type: "background",
		content: label,
		title: label,
		className: `milestone-band milestone-band-${milestonePhaseTones[kind] ?? "neutral"}`,
		start,
		end: endTime,
	};

	const boxItem: TimelineItem = {
		id: boxId,
		type: "point",
		group: MilestonesGroup,
		title: label,
		content: el.ref,
		align: "left",
		start,
	};

	return [bgItem, boxItem];
};

const createIncidentWindowTimelineItems = (r: TimelineRange, closed: boolean) => {
	const windowKey = "incident-window";
	const windowBg: TimelineItem = {
		id: `${windowKey}-bg`,
		start: r.start,
		end: r.end,
		type: "background",
		content: "",
		className: "incident-window",
	};
	const windowStartPoint: TimelineItem = {
		id: `${windowKey}-start`,
		type: "point",
		title: "",
		group: IncidentGroup,
		content: "Incident Opened",
		align: "left",
		selectable: false,
		start: r.start,
	};
	const windowEndPoint: TimelineItem = {
		id: `${windowKey}-end`,
		type: "point",
		title: "",
		group: IncidentGroup,
		content: "Incident Closed",
		align: "left",
		selectable: false,
		start: r.end,
	};
	return closed ? [windowBg, windowStartPoint, windowEndPoint] : [windowStartPoint];
};

const isMilestoneItem = (item: TimelineItem) => {
	return item.group === MilestonesGroup;
};

class TimelineEventsState {
	items: DataSet<TimelineItem>;
	analysis = useSystemAnalysisController();
	incidentAnalysis = useIncidentAnalysis();
	timeline = $state.raw<Timeline>();
	timelineElements = new Map<string, TimelineEventElement>();

	events = $derived(
		this.analysis.entries
			.map(systemAnalysisEntryToTimelineEntry)
			.filter((event): event is TimelineAnalysisEntry => !!event)
	);

	constructor(items: DataSet<TimelineItem>) {
		this.items = items;
		watch(
			() => this.events,
			(evs) => {
				this.onEventsDataUpdated(evs);
			}
		);
	}

	setTimeline(t: Timeline) {
		this.timeline = t;
	}

	clear() {
		this.timelineElements.forEach((c) => {
			c.unmount();
		});
		this.timelineElements.clear();
	}

	onEventsDataUpdated(events: TimelineAnalysisEntry[]) {
		const eventsMap = new Map(events.map((ev) => [ev.id, ev]));
		const removeIds: string[] = [];

		this.items.forEach((item, rawId) => {
			if (!isEventItem(item)) return;
			const id = String(rawId);
			if (!eventsMap.has(id)) removeIds.push(id);
		});

		this.removeEventIds(removeIds);
		eventsMap.forEach((ev) => {
			this.updateEvent(ev);
		});

		flushItemsAndRedrawTimeline(this.items, this.timeline);
	}

	updateEvent(event: TimelineAnalysisEntry) {
		let el = this.timelineElements.get(event.id);
		if (!el) {
			el = new TimelineEventElement(event, this.incidentAnalysis.selectEntry);
			this.timelineElements.set(event.id, el);
		} else {
			el.props.event = event;
		}
		const item = createTimelineEventItem(event, el.ref);
		this.items.update(item);
	}

	removeEventIds(ids: string[]) {
		this.items.remove(ids);
		ids.forEach((id) => {
			const el = this.timelineElements.get(id);
			if (el) el.unmount();
			this.timelineElements.delete(id);
		});
	}

	onEventChanged() {
		this.analysis.refreshEntries();
	}

	setSelected(id: string, selected: boolean) {
		const el = this.timelineElements.get(id);
		if (el) el.props.selected = selected;
	}
}

class TimelineMilestoneElement {
	props = $state<TimelineMilestoneComponentProps>({ selected: false });
	ref = document.createElement("div");
	component: ReturnType<typeof mount> | undefined;
	/** Resolves once the label is rendered, so the timeline can measure it. */
	mounted: Promise<void>;

	constructor(milestone: IncidentMilestone, onSelect: TimelineMilestoneComponentProps["onSelect"]) {
		this.props.onSelect = onSelect;
		this.ref.setAttribute("milestone-id", $state.snapshot(milestone.id));
		this.props.milestone = milestone;
		this.mounted = tick().then(() => {
			this.component = mount(IncidentTimelineMilestoneItemContent, {
				target: this.ref,
				props: this.props,
			});
		});
	}

	unmount() {
		if (this.component) unmount(this.component);
		this.ref.remove();
	}
}

class TimelineMilestonesState {
	private analysis = useIncidentAnalysis();
	items: DataSet<TimelineItem>;
	timeline = $state.raw<Timeline>();
	timelineElements = new Map<string, TimelineMilestoneElement>();
	incident = $state.raw<Incident>();
	incidentEnd = $derived(
		this.incident?.attributes.resolvedAt ? new Date(this.incident.attributes.resolvedAt) : new Date()
	);

	milestonesQuery = createQuery(() => ({
		...listIncidentMilestonesOptions({ path: { id: this.incident?.id ?? "" } }),
		enabled: !!this.incident,
	}));
	milestones = $derived(this.milestonesQuery.data?.data || []);

	constructor(items: DataSet<TimelineItem>) {
		this.items = items;
		watch(
			() => this.milestones,
			() => {
				this.onMilestonesDataUpdated();
			}
		);
	}

	clear() {
		this.timelineElements.forEach((c) => c.unmount());
		this.timelineElements.clear();
	}

	setTimeline(t: Timeline) {
		this.timeline = t;
	}

	setIncident(inc: Incident) {
		this.incident = inc;
	}

	onMilestonesDataUpdated() {
		const dataMap = new Map(this.milestones.map((m) => [m.id, m]));
		const removeIds: string[] = [];

		this.items.forEach((item, rawId) => {
			if (!isMilestoneItem(item)) return;
			const msId = String(rawId).split("_")[0];
			if (!dataMap.get(msId)) removeIds.push(msId);
		});

		this.removeMilestoneIds(removeIds);

		const sortedMilestones = this.milestones.toSorted((a: IncidentMilestone, b: IncidentMilestone) => {
			return new Date(a.attributes.timestamp).valueOf() - new Date(b.attributes.timestamp).valueOf();
		});
		sortedMilestones.forEach((ms, idx, arr) => {
			this.setMilestone(ms, arr.at(idx + 1));
		});

		flushItemsAndRedrawTimeline(this.items, this.timeline);
	}

	setMilestone(ms: IncidentMilestone, nextMs?: IncidentMilestone) {
		let el = this.timelineElements.get(ms.id);
		if (!el) {
			el = new TimelineMilestoneElement(ms, this.analysis.selectMilestone);
			this.timelineElements.set(ms.id, el);
		}

		el.props.milestone = ms;
		const endDate = nextMs ? new Date(nextMs.attributes.timestamp) : this.incidentEnd;
		const msItems = createMilestoneTimelineItems(el, ms, endDate);
		this.items.update(msItems);

		// The timeline measures labels when an item updates, and stacks overlapping labels onto
		// separate rows. Update again once the label has rendered so it is measured at full width.
		void el.mounted.then(() => {
			if (this.items.get(msItems[1].id)) {
				this.items.update(msItems[1]);
			}
		});
	}

	setSelected(id: string, selected: boolean) {
		const msId = id.split("_")[0];
		const el = this.timelineElements.get(msId);
		if (el) el.props.selected = selected;
	}

	removeMilestoneIds(ids: string[]) {
		let itemIds: string[] = [];
		ids.forEach((id) => {
			itemIds.push(...getMilestoneIds(id));
			const el = this.timelineElements.get(id);
			el?.unmount();
			this.timelineElements.delete(id);
		});
		this.items.remove(itemIds);
	}
}

export class IncidentTimelineController {
	view = useIncidentView();
	incident = $derived(this.view.incident);

	incidentAnalysis = useIncidentAnalysis();
	entries = $derived(this.incidentAnalysis.systemAnalysis.entries);

	items = new DataSet<TimelineItem>([]);
	events = new TimelineEventsState(this.items);
	milestones = new TimelineMilestonesState(this.items);

	timeline = $state.raw<Timeline>();

	incidentWindow = $state.raw<TimelineRange>({ start: 0, end: 0 });
	viewWindow = $state.raw<TimelineRange>({ start: 0, end: 0 });
	viewBounds = $state.raw<TimelineRange>({ start: 0, end: 0 });

	selectedItems = new SvelteSet<string>();
	/** Start times of the event items, kept in step with the item data set. */
	eventItemStarts = $state.raw<{ id: string; start: number }[]>([]);

	private timelineContainer?: HTMLElement;

	constructor() {
		this.items.clear();

		watch(
			() => [this.incidentAnalysis.selectedEntryId, this.incidentAnalysis.selectedMilestoneId],
			() => this.applyEntrySelection()
		);

		this.items.on("*", () => {
			this.syncEventItemStarts();
			this.onItemsUpdate();
		});

		watch(
			() => this.incident,
			(inc) => {
				this.onIncidentUpdate(inc);
			}
		);
		onMount(() => {
			return () => {
				this.cleanup();
			};
		});
	}

	mountTimeline(ref: HTMLElement) {
		if (this.timeline) {
			this.timeline.destroy();
		}

		if (this.incident) this.setIncidentWindow(this.incident);
		this.timelineContainer = ref;
		this.timeline = this.createTimeline(ref, this.items as DataItemCollectionType);

		this.timeline.on("select", (e) => {
			this.onTimelineSelect(e);
		});
		this.timeline.on("rangechange", (e) => {
			this.onTimelineRangeChanged(e);
		});

		this.events.setTimeline(this.timeline);
		this.milestones.setTimeline(this.timeline);

		if (this.incident) {
			this.updateTimelineViewBounds(this.timeline);
			this.applyEntrySelection();
		}
	}

	createTimeline(ref: HTMLElement, items: DataItemCollectionType) {
		const timelineOpts: TimelineOptions = {
			height: "100%",
			onInitialDrawComplete: () => {
				const selectedTime = this.incidentAnalysis.selectedEntry?.attributes.occurredAt;
				const selected = selectedTime ? new Date(selectedTime).valueOf() : undefined;
				this.timeline?.setWindow(
					(selected ?? this.incidentWindow.start) - OneHour,
					(selected ?? this.incidentWindow.end) + OneHour,
					{ animation: false }
				);
				this.applyEntrySelection();
			},
			stack: true,
			zoomMin: 1000 * 60,
			zoomMax: 1000 * 60 * 60 * 24 * 7,
			showCurrentTime: false,
		};

		const timelineGroups: DataGroup[] = [
			{ id: IncidentGroup, title: "Incident", content: "" },
			{ id: EventsGroup, title: "Events", content: "" },
			{ id: MilestonesGroup, title: "Milestones", content: "" },
		];

		return new Timeline(ref, items, timelineGroups, timelineOpts);
	}

	/**
	 * Resolves the item and time under a context-menu event and selects that item. An event outside the
	 * timeline, on the minimap, maps its horizontal position onto the view bounds.
	 */
	contextMenuTarget(event: MouseEvent, container: HTMLElement) {
		const timeline = this.timeline;
		if (timeline && event.target instanceof Node && this.timelineContainer?.contains(event.target)) {
			const props = timeline.getEventProperties(event);
			const item = props.item == null ? undefined : (this.items.get(props.item) ?? undefined);
			if (item) timeline.setSelection(item.id);
			return { item, timestampMs: props.time.valueOf() };
		}
		const rect = container.getBoundingClientRect();
		const position = (event.x - rect.x) / rect.width;
		const bounds = this.viewBounds;
		return { item: undefined, timestampMs: bounds.start + (bounds.end - bounds.start) * position };
	}

	private syncEventItemStarts() {
		this.eventItemStarts = this.items
			.get({ filter: isEventItem })
			.map((item) => ({ id: item.id.toString(), start: new Date(item.start).valueOf() }));
	}

	onItemsUpdate() {
		if (!this.timeline) return;
		this.updateTimelineViewBounds(this.timeline);
		this.applyEntrySelection();
	}

	onIncidentUpdate(inc?: Incident) {
		if (!inc) return;
		this.milestones.setIncident(inc);
		this.setIncidentWindow(inc);
	}

	setIncidentWindow(inc: Incident) {
		const start = new Date(inc.attributes.openedAt).valueOf();
		const closedAt = inc.attributes.resolvedAt ? Date.parse(inc.attributes.resolvedAt) : NaN;
		const closed = Number.isFinite(closedAt) && closedAt >= start;
		const end = closed ? closedAt : start;

		this.incidentWindow = { start, end };
		if (!closed) this.items.remove(["incident-window-bg", "incident-window-end"]);
		this.items.update(createIncidentWindowTimelineItems(this.incidentWindow, closed));
	}

	updateTimelineViewBounds(tl: Timeline) {
		let min = this.incidentWindow.start.valueOf();
		let max = this.incidentWindow.end.valueOf();
		this.items.forEach((item) => {
			const d = new Date(item.start.valueOf()).valueOf();
			if (d < min) min = d;
			if (d > max) max = d;
		});

		// TODO: offset as % of range?
		const offset = 2 * OneHour;

		const offsetMin = min - offset;
		const offsetMax = max + offset;

		tl.setOptions({ min: offsetMin, max: offsetMax });
		this.viewBounds = { start: offsetMin, end: offsetMax };
	}

	cleanup() {
		this.items.clear();
		this.events.clear();
		this.milestones.clear();
		this.timeline?.destroy();
	}

	private focusedItemId?: string;
	applyEntrySelection() {
		for (const selected of this.selectedItems) {
			this.events.setSelected(selected, false);
			this.milestones.setSelected(selected, false);
		}
		this.selectedItems.clear();
		const entryId = this.incidentAnalysis.selectedEntryId;
		const milestoneId = this.incidentAnalysis.selectedMilestoneId;
		let id: string | undefined;
		if (entryId && this.events.timelineElements.has(entryId)) {
			id = entryId;
			this.events.setSelected(id, true);
		} else if (milestoneId && this.milestones.timelineElements.has(milestoneId)) {
			id = milestoneId + "_box";
			this.milestones.setSelected(id, true);
		}
		this.timeline?.setSelection(id ? [id] : []);
		if (id) {
			this.selectedItems.add(id);
			if (this.timeline && this.focusedItemId !== id) {
				const item = this.items.get(id);
				if (item) this.timeline.moveTo(item.start, { animation: false });
			}
		}
		this.focusedItemId = id;
	}

	onTimelineSelect(e: TimelineSelectEvent) {
		const id = e.items.map(String)[0];
		if (!id) return;
		if (this.events.timelineElements.has(id)) {
			void this.incidentAnalysis.selectEntry(id, this.events.timelineElements.get(id)?.ref);
		} else if (this.items.get(id)?.group === MilestonesGroup) {
			const milestoneId = id.split("_")[0];
			void this.incidentAnalysis.selectMilestone(
				milestoneId,
				this.milestones.timelineElements.get(milestoneId)?.ref
			);
		}
	}

	onTimelineRangeChanged(e: TimelineRangeChangeEvent) {
		const start = e.start.valueOf();
		const end = e.end.valueOf();
		this.viewWindow = { start, end };
	}

	onEventChanged() {
		this.events.onEventChanged();
	}
}

const ctx = new Context<IncidentTimelineController>("IncidentTimelineController");
export const initIncidentTimeline = () => ctx.set(new IncidentTimelineController());
export const useIncidentTimelineController = () => ctx.get();
