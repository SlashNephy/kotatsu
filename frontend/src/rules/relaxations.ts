// 止まったルールの条件をゆるめる候補を作る (設計書 4.3、#3276)。

import { hasRuleTargets, toConditionsInput, type ConditionsForm } from '../conditions/form';

// RelaxationKind は、条件のゆるめ方。曜日と時間帯を外す、局を外す、最後の録画の作品名で探す。
export type RelaxationKind = 'time' | 'service' | 'title';

export type Relaxation = {
  kind: RelaxationKind;
  // patch は、候補を選んだときに変える条件。
  patch: Partial<ConditionsForm>;
};

// relaxationsOf は、条件 form を 1 か所だけゆるめる候補を返す。workTitle は、最後に録った録画の作品名。
// 今の条件と変わらない候補は返さない。含めるキーワードがなければ、曜日や局を外すと広がりすぎるので、その候補も返さない。
export function relaxationsOf(
  form: ConditionsForm,
  workTitle: string | null | undefined,
): Relaxation[] {
  const current = toConditionsInput(form);
  const candidates: Relaxation[] = [];
  if (current.keywords.length > 0) {
    candidates.push(
      { kind: 'time', patch: { timeRanges: [] } },
      { kind: 'service', patch: { services: [], channelTypes: [] } },
    );
  }
  if (workTitle != null && workTitle !== '') {
    candidates.push({
      kind: 'title',
      patch: {
        keywords: [{ text: workTitle, regexp: false, caseSensitive: false, fields: ['NAME'] }],
        keywordMatch: 'ALL',
      },
    });
  }

  return candidates.filter(({ patch }) => {
    const relaxed = { ...form, ...patch };

    return (
      hasRuleTargets(relaxed) &&
      JSON.stringify(toConditionsInput(relaxed)) !== JSON.stringify(current)
    );
  });
}
