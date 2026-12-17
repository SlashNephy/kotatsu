/**
 * @generated SignedSource<<5d1e52a35bcba32ed5ac6870fd79d4da>>
 * @relayHash b8d545428ac244787bc31b0f3d9cc211
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 91db302c6a8d8d3e121dd1434f32152fdd8c23a00d1bfeab0496cbd91d8c0c73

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
export type UnknownDRCSListMutation$variables = {
  input: SystemSettingsInput;
};
export type UnknownDRCSListMutation$data = {
  readonly updateSystemSettings: {
    readonly drcsReplacements: ReadonlyArray<{
      readonly md5: string;
      readonly text: string;
    }>;
  };
};
export type UnknownDRCSListMutation = {
  response: UnknownDRCSListMutation$data;
  variables: UnknownDRCSListMutation$variables;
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
        "concreteType": "DrcsReplacement",
        "kind": "LinkedField",
        "name": "drcsReplacements",
        "plural": true,
        "selections": [
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "md5",
            "storageKey": null
          },
          {
            "alias": null,
            "args": null,
            "kind": "ScalarField",
            "name": "text",
            "storageKey": null
          }
        ],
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
    "name": "UnknownDRCSListMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "UnknownDRCSListMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "cacheID": "b8d545428ac244787bc31b0f3d9cc211",
    "id": "91db302c6a8d8d3e121dd1434f32152fdd8c23a00d1bfeab0496cbd91d8c0c73",
    "metadata": {},
    "name": "UnknownDRCSListMutation",
    "operationKind": "mutation",
    "text": "mutation UnknownDRCSListMutation(\n  $input: SystemSettingsInput!\n) {\n  updateSystemSettings(input: $input) {\n    drcsReplacements {\n      md5\n      text\n    }\n  }\n}\n"
  }
};
})();

(node as any).hash = "bd41c21534e599a36c3dfe15983ba795";

export default node;
