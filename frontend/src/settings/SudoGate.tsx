import { Card, Stack } from '@mantine/core';
import { ShieldCheck } from 'lucide-react';
import { createContext, Suspense, use, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { authApi } from '../auth/api';
import { Reauthenticate, type ReauthenticationMethods } from '../auth/Reauthenticate';
import { PageLoader, CardTitle } from '../futon';

type Props = {
  methods: ReauthenticationMethods;
  // returnTo は、IdP で再認証したときに戻す、この画面のパス。
  returnTo: string;
  // framed は、本人確認を枠のあるカードに入れるかどうか。既にカードの中にあるときは false にし、枠を重ねない。
  framed?: boolean;
  children: ReactNode;
};

// SudoCheckContext は、始めてある「本人確認が必要か」の問い合わせ。
const SudoCheckContext = createContext<Promise<boolean> | null>(null);

// checkRecent は、直近に認証しているかを問い合わせる。確認できなくても、内容は出す。必要なら、操作のときに再認証を求められる。
const checkRecent = () =>
  authApi.reauthenticationStatus().then(
    ({ recent }) => recent,
    () => true,
  );

// SudoCheck は、本人確認が必要かの問い合わせを、画面のデータの読み込みと同時に始める。画面の Suspense の外側に置く。
// SudoGate の中で始めると、データを読み終えてから問い合わせるので、読み込みのスピナーが 2 度出る。
export function SudoCheck({ children }: { children: ReactNode }) {
  const [check] = useState(checkRecent);

  return <SudoCheckContext value={check}>{children}</SudoCheckContext>;
}

// SudoGate は、重要な操作のある画面 (か、その一部) を、開いたときに、必要なら本人確認してから出す (設計書 9.5、#981)。
// 入力の途中で再認証を求めると、IdP での再認証はページを離れるので、入力が消えてしまう。開いたときに確認しておけば、
// 入力を始める前に済む。直近 10 分以内に認証していれば、そのまま出す。
// 開いている間に期限が切れたときは、操作のときに useReauthGate が改めて再認証を求める。
// 外側に SudoCheck がなければ、ここで問い合わせ、その間はスピナーを出す。
export function SudoGate(props: Props) {
  const check = use(SudoCheckContext);
  if (check !== null) {
    return <Gate {...props} check={check} />;
  }

  return (
    <SudoCheck>
      <Suspense fallback={<PageLoader />}>
        <SudoGate {...props} />
      </Suspense>
    </SudoCheck>
  );
}

function Gate({
  methods,
  returnTo,
  framed = true,
  children,
  check,
}: Props & { check: Promise<boolean> }) {
  const { t } = useTranslation();
  const recent = use(check);
  const [done, setDone] = useState(false);

  if (!recent && !done) {
    const form = (
      <Stack gap="xs">
        <CardTitle icon={ShieldCheck}>{t('settings.reauth.title')}</CardTitle>
        <Reauthenticate
          methods={methods}
          returnTo={returnTo}
          description={t('settings.reauth.sudoDescription')}
          onDone={() => setDone(true)}
        />
      </Stack>
    );

    return framed ? <Card withBorder>{form}</Card> : form;
  }

  return <>{children}</>;
}
