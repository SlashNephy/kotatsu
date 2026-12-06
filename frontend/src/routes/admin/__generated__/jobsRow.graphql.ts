/**
 * @generated SignedSource<<11e45b812a49c212f9e248fba5cbe25f>>
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

import { ReaderInlineDataFragment } from 'relay-runtime';
export type JobState = "AVAILABLE" | "CANCELLED" | "COMPLETED" | "DISCARDED" | "PENDING" | "RETRYABLE" | "RUNNING" | "SCHEDULED" | "%future added value";
import { FragmentRefs } from "relay-runtime";
export type jobsRow$data = {
  readonly attempt: number;
  readonly attemptedAt: string | null | undefined;
  readonly cancellable: boolean;
  readonly createdAt: string;
  readonly errors: ReadonlyArray<{
    readonly at: string;
    readonly attempt: number;
    readonly message: string;
  }>;
  readonly finalizedAt: string | null | undefined;
  readonly id: string;
  readonly kind: string;
  readonly maxAttempts: number;
  readonly progress: {
    readonly ratio: number;
    readonly remainingSeconds: number | null | undefined;
  } | null | undefined;
  readonly queue: string;
  readonly recording: {
    readonly id: string;
    readonly name: string;
  } | null | undefined;
  readonly retryable: boolean;
  readonly scheduledAt: string;
  readonly state: JobState;
  readonly " $fragmentType": "jobsRow";
};
export type jobsRow$key = {
  readonly " $data"?: jobsRow$data;
  readonly " $fragmentSpreads": FragmentRefs<"jobsRow">;
};

const node: ReaderInlineDataFragment = {
  "kind": "InlineDataFragment",
  "name": "jobsRow"
};

(node as any).hash = "dc9ba49d0a0c2b16092449f1744f876c";

export default node;
