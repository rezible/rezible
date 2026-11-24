import { expect, test } from "bun:test";
import type { SituationNotice } from "$lib/api";
import { noticeLines } from "./notices";

const notice = (attributes: Partial<SituationNotice>): SituationNotice => ({
	channelId: "C0AAA1",
	channelName: "incidents",
	status: "sending",
	...attributes,
});

test("a posted notice links to its message", () => {
	const permalink = "https://example.slack.com/archives/C0AAA1/p1";

	const [line] = noticeLines([notice({ status: "posted", permalink })]);

	expect(line).toMatchObject({ kind: "posted", channel: "#incidents", href: permalink, retryable: false });
});

test("a posted notice without a known link is not a link", () => {
	const [line] = noticeLines([notice({ status: "posted" })]);

	expect(line.href).toBeUndefined();
});

test("a sending notice is being posted", () => {
	const [line] = noticeLines([notice({ status: "sending" })]);

	expect(line).toMatchObject({ kind: "posting", text: "Posting to #incidents…", retryable: false });
});

test("a posted notice being updated stays posted", () => {
	const permalink = "https://example.slack.com/archives/C0AAA1/p1";

	const [line] = noticeLines([notice({ status: "sending", permalink })]);

	expect(line).toMatchObject({ kind: "posted", href: permalink, retryable: false });
	expect(line.text).toBeUndefined();
});

test("a failed notice gives its error and can be retried", () => {
	const lines = noticeLines([notice({ status: "failed", error: "not_in_channel" })]);

	expect(lines[0]).toMatchObject({
		kind: "not-posted",
		text: "Couldn't post to #incidents: not_in_channel",
		retryable: true,
	});
});

test("a failed update of a posted notice keeps its link and can be retried", () => {
	const permalink = "https://example.slack.com/archives/C0AAA1/p1";

	const [line] = noticeLines([notice({ status: "failed", error: "ratelimited", permalink })]);

	expect(line).toMatchObject({
		kind: "posted",
		channel: "#incidents",
		href: permalink,
		text: "couldn't update: ratelimited",
		retryable: true,
	});
});

test("a skipped notice is shown like a failed one, without retry", () => {
	const lines = noticeLines([notice({ status: "skipped", error: "hourly notice limit reached" })]);

	expect(lines[0]).toMatchObject({
		kind: "not-posted",
		text: "Couldn't post to #incidents: hourly notice limit reached",
		retryable: false,
	});
});

test("a channel whose name is not known shows its ID", () => {
	const [line] = noticeLines([notice({ channelName: undefined })]);

	expect(line.channel).toBe("C0AAA1");
});
