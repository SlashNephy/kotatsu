/**
 * @generated SignedSource<<0c8106673ef9d8bd21ee633d5b60ddbe>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ReaderInlineDataFragment } from 'relay-runtime';
export type NotificationKind = "ANIME_RECORDED" | "ANIME_RECORD_FAILED" | "DRAMA_RECORDED" | "DRAMA_RECORD_FAILED" | "LINEUP_CHANGED" | "RECORDING_COMPLETED" | "RECORDING_FAILED" | "RECORDING_STARTED" | "RECORDING_STOPPED" | "RESERVATION_CONFLICT" | "RULE_STALLED" | "SCRAMBLED_RECORDINGS" | "STORAGE_LOW" | "TUNER_SERVER_UNREACHABLE" | "WATCH_REMINDER" | "%future added value";
import { FragmentRefs } from "relay-runtime";
export type NotificationListRow$data = {
  readonly externalUrl: string | null | undefined;
  readonly id: string;
  readonly kind: NotificationKind;
  readonly message: string;
  readonly occurredAt: string;
  readonly payload: string;
  readonly readAt: string | null | undefined;
  readonly url: string | null | undefined;
  readonly " $fragmentType": "NotificationListRow";
};
export type NotificationListRow$key = {
  readonly " $data"?: NotificationListRow$data;
  readonly " $fragmentSpreads": FragmentRefs<"NotificationListRow">;
};

const node: ReaderInlineDataFragment = {
  "kind": "InlineDataFragment",
  "name": "NotificationListRow"
};

(node as any).hash = "996f29e37a9e67fc98fadc31edc59378";

export default node;
