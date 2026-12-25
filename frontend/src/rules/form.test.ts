import { describe, expect, test } from 'vitest';

import { emptyRuleForm, fromRule, toInput, toSaveInput, type RuleData } from './form';

// imported は、EPGStation からインポートしたような、画面で編集しない項目まで埋まったルール。
const imported: RuleData = {
  name: '名探偵',
  memo: 'メモ',
  enabled: true,
  conditions: {
    keywords: [{ text: '^名探偵', regexp: true, caseSensitive: true, fields: ['NAME'] }],
    keywordMatch: 'ANY',
    excludeKeywords: [
      { text: '再放送', regexp: false, caseSensitive: false, fields: ['NAME', 'DESCRIPTION'] },
    ],
    channelTypes: ['GR'],
    services: [{ id: 'U2VydmljZTox' }],
    excludeServices: [{ id: 'U2VydmljZToy' }],
    genres: [{ lv1: 7, lv2: 0 }],
    excludeGenres: [{ lv1: 0, lv2: null }],
    timeRanges: [{ weekdays: [6], startMinute: 18 * 60, durationMinutes: 90 }],
    minDurationSeconds: 1200,
    maxDurationSeconds: 7200,
    freeOnly: true,
    marks: ['新'],
    excludeMarks: ['再'],
  },
  settings: {
    poolId: 'main',
    fileNameTemplate: '{{.Name}}',
    startMarginSeconds: 5,
    endMarginSeconds: 10,
    priority: 3,
    joinSegments: false,
    detectCm: true,
    generateCaptions: true,
    transcodePreset: '720p',
    transcodeFrameRate: '60',
    cmDetector: 'LOGO',
  },
  validFrom: '2026-10-01T00:00:00Z',
  validUntil: null,
  avoidDuplicates: true,
  duplicateWindowDays: 30,
  followEventRelay: false,
  bundleSameEpisodes: true,
  skipEarlierEpisodes: true,
};

describe('fromRule と toInput', () => {
  test('画面で編集しない項目も、保存し直したときに失わない', () => {
    expect(toInput(fromRule(imported))).toEqual({
      name: '名探偵',
      memo: 'メモ',
      enabled: true,
      conditions: {
        keywords: [{ text: '^名探偵', regexp: true, caseSensitive: true, fields: ['NAME'] }],
        keywordMatch: 'ANY',
        excludeKeywords: [
          { text: '再放送', regexp: false, caseSensitive: false, fields: ['NAME', 'DESCRIPTION'] },
        ],
        channelTypes: ['GR'],
        services: ['U2VydmljZTox'],
        excludeServices: ['U2VydmljZToy'],
        genres: [{ lv1: 7, lv2: 0 }],
        excludeGenres: [{ lv1: 0, lv2: null }],
        timeRanges: [{ weekdays: [6], startMinute: 18 * 60, durationMinutes: 90 }],
        minDurationSeconds: 1200,
        maxDurationSeconds: 7200,
        freeOnly: true,
        marks: ['新'],
        excludeMarks: ['再'],
      },
      settings: {
        poolId: 'main',
        fileNameTemplate: '{{.Name}}',
        startMarginSeconds: 5,
        endMarginSeconds: 10,
        priority: 3,
        joinSegments: false,
        detectCm: true,
        generateCaptions: true,
        transcodePreset: '720p',
        transcodeFrameRate: '60',
        cmDetector: 'LOGO',
      },
      validFrom: '2026-10-01T00:00:00Z',
      validUntil: null,
      avoidDuplicates: true,
      duplicateWindowDays: 30,
      followEventRelay: false,
      bundleSameEpisodes: true,
      skipEarlierEpisodes: true,
    });
  });
});

describe('emptyRuleForm', () => {
  test('前のエピソードを録らない設定は、新しいルールでも切から始める (#1499)', () => {
    expect(toInput(emptyRuleForm()).skipEarlierEpisodes).toBe(false);
  });
});

describe('toInput', () => {
  test('重複を避けないときは、期間を送らない', () => {
    const form = { ...emptyRuleForm(), avoidDuplicates: false, duplicateWindowDays: 30 };
    expect(toInput(form).duplicateWindowDays).toBeNull();
  });
});

describe('toSaveInput', () => {
  test.each<[string, RuleData['group'], string | null]>([
    ['グループに入ったルールは、そのグループのまま保存する', { id: 'RuleGroup:1' }, 'RuleGroup:1'],
    ['グループのないルールは、null を送り、グループに入れない', null, null],
  ])('%s (#1493)', (_, group, want) => {
    const form = fromRule({ ...imported, group });
    expect(toSaveInput(form).groupId).toBe(want);
    // プレビューに送る入力には、グループを含めない。グループを変えても、プレビューを問い合わせ直さないためである。
    expect(toInput(form)).not.toHaveProperty('groupId');
  });
});
