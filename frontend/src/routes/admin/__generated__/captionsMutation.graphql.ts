/**
 * @generated SignedSource<<3b1edf792b7cf7ac184455a6137fe930>>
 * @relayHash 1ee1bcf1397a7ca440bc4114b47b705c
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 98fa1cdea63a22ca77fa6813ad931d3ac67b51cb14e274123c236739592ffdec

import { ConcreteRequest } from 'relay-runtime';
export type CMDetector = "FFMPEG" | "LOGO" | "%future added value";
export type CommentSource = "NICOLOG" | "NX_JIKKYO" | "%future added value";
export type PostProcessingKind = "AUTO_CAPTIONS" | "CM_DETECT" | "TRANSCODE" | "%future added value";
export type SystemSettingsInput = {
  animeLinkingEnabled?: boolean | null | undefined;
  archiveRetentionDays?: number | null | undefined;
  auditClientInfoRetentionDays?: number | null | undefined;
  auditRetentionDays?: number | null | undefined;
  captionThreads?: number | null | undefined;
  captureMinFreeBytes?: number | null | undefined;
  cmDetector?: CMDetector | null | undefined;
  commentSources?: ReadonlyArray<CommentSource> | null | undefined;
  dataBroadcastIpEnabled?: boolean | null | undefined;
  dramaLinkingEnabled?: boolean | null | undefined;
  drcsReplacements?: ReadonlyArray<DrcsReplacementInput> | null | undefined;
  epgstationApiEnabled?: boolean | null | undefined;
  externalPlayerUrlsEnabled?: boolean | null | undefined;
  hibpEnabled?: boolean | null | undefined;
  historyMaxDrops?: number | null | undefined;
  iptvFeedsEnabled?: boolean | null | undefined;
  jikkyoChannels?: ReadonlyArray<JikkyoChannelOverrideInput> | null | undefined;
  mcpEnabled?: boolean | null | undefined;
  networkActivityEnabled?: boolean | null | undefined;
  networkActivityRetentionDays?: number | null | undefined;
  notificationRetentionDays?: number | null | undefined;
  postProcessingWindows?: ReadonlyArray<PostProcessingWindowInput> | null | undefined;
  recordingDefaults?: RecordingSettingsOverridesInput | null | undefined;
  recordingDownloadsEnabled?: boolean | null | undefined;
  ruleDefaults?: RuleDefaultsInput | null | undefined;
  sleepControlEnabled?: boolean | null | undefined;
  thumbnailPreviewsEnabled?: boolean | null | undefined;
  timeshiftWhileWatching?: boolean | null | undefined;
  timeshiftWhileWatchingRetentionSeconds?: number | null | undefined;
  tvtplayChaptersEnabled?: boolean | null | undefined;
  watchProgressRetentionDays?: number | null | undefined;
  webPushSubject?: string | null | undefined;
};
export type RecordingSettingsOverridesInput = {
  cmDetector?: CMDetector | null | undefined;
  detectCm?: boolean | null | undefined;
  endMarginSeconds?: number | null | undefined;
  fileNameTemplate?: string | null | undefined;
  generateCaptions?: boolean | null | undefined;
  joinSegments?: boolean | null | undefined;
  poolId?: string | null | undefined;
  priority?: number | null | undefined;
  startMarginSeconds?: number | null | undefined;
  transcodeFrameRate?: string | null | undefined;
  transcodePreset?: string | null | undefined;
};
export type RuleDefaultsInput = {
  avoidDuplicates?: boolean | null | undefined;
  bundleSameEpisodes?: boolean | null | undefined;
  clearDuplicateWindowDays?: boolean;
  duplicateWindowDays?: number | null | undefined;
  followEventRelay?: boolean | null | undefined;
};
export type DrcsReplacementInput = {
  md5: string;
  text?: string | null | undefined;
};
export type JikkyoChannelOverrideInput = {
  channelId?: string | null | undefined;
  networkId: number;
  serviceId: number;
};
export type PostProcessingWindowInput = {
  end?: string | null | undefined;
  kind: PostProcessingKind;
  start?: string | null | undefined;
};
export type captionsMutation$variables = {
  input: SystemSettingsInput;
};
export type captionsMutation$data = {
  readonly updateSystemSettings: {
    readonly updatedAt: string | null | undefined;
  };
};
export type captionsMutation = {
  response: captionsMutation$data;
  variables: captionsMutation$variables;
};

const node: ConcreteRequest = (function(){
var v0 = [
  {
    "defaultValue": null,
    "kind": "LocalArgument",
    "name": "input"
  }
],
v1 = [
  {
    "alias": null,
    "args": [
      {
        "kind": "Variable",
        "name": "input",
        "variableName": "input"
      }
    ],
    "concreteType": "SystemSettings",
    "kind": "LinkedField",
    "name": "updateSystemSettings",
    "plural": false,
    "selections": [
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "updatedAt",
        "storageKey": null
      }
    ],
    "storageKey": null
  }
];
return {
  "fragment": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Fragment",
    "metadata": null,
    "name": "captionsMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "captionsMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "1ee1bcf1397a7ca440bc4114b47b705c",
    "id": "98fa1cdea63a22ca77fa6813ad931d3ac67b51cb14e274123c236739592ffdec",
    "metadata": {},
    "name": "captionsMutation",
    "operationKind": "mutation",
    "text": "mutation captionsMutation(\n  $input: SystemSettingsInput!\n) {\n  updateSystemSettings(input: $input) {\n    updatedAt\n  }\n}\n"
  }
};
})();

(node as any).hash = "692c5f5146abd2d512cd7d21a0e9cdc3";

export default node;
