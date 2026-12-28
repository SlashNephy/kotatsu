/**
 * @generated SignedSource<<983c89533ee4e01494dd5acbd4119251>>
 * @relayHash 897f0e4122e7466726e192242ac868f9
 * @lightSyntaxTransform
 */

/* tslint:disable */
/* eslint-disable */
// @ts-nocheck

// @relayRequestID 6fb01e11657a44d0e22da69f823b298800885c8637f8cdebf0e24c4194e5c46a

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
export type integrationsSystemSettingsMutation$variables = {
  input: SystemSettingsInput;
};
export type integrationsSystemSettingsMutation$data = {
  readonly updateSystemSettings: {
    readonly commentSources: ReadonlyArray<CommentSource>;
    readonly updatedAt: string | null | undefined;
  };
};
export type integrationsSystemSettingsMutation = {
  response: integrationsSystemSettingsMutation$data;
  variables: integrationsSystemSettingsMutation$variables;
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
      },
      {
        "alias": null,
        "args": null,
        "kind": "ScalarField",
        "name": "commentSources",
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
    "name": "integrationsSystemSettingsMutation",
    "selections": (v1/*:: as any*/),
    "type": "Mutation",
    "abstractKey": null
  },
  "kind": "Request",
  "operation": {
    "argumentDefinitions": (v0/*:: as any*/),
    "kind": "Operation",
    "name": "integrationsSystemSettingsMutation",
    "selections": (v1/*:: as any*/)
  },
  "params": {
    "id": "6fb01e11657a44d0e22da69f823b298800885c8637f8cdebf0e24c4194e5c46a",
    "metadata": {},
    "name": "integrationsSystemSettingsMutation",
    "operationKind": "mutation",
    "text": null
  }
};
})();

(node as any).hash = "18f243b4a34873b02fb50c383bcf7a04";

export default node;
