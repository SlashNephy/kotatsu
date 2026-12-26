import { useTranslation } from 'react-i18next';

import { InfoField } from '../futon';
import { AutoSaveTextInput } from '../settings/AutoSaveFields';
import { useDeviceSave } from '../settings/useAutoSave';
import { normalizeZipcode, useDataBroadcastZipcode } from './dataBroadcastZipcode';

// DataBroadcastZipcodeInput は、データ放送の受信機の郵便番号の入力欄 (#442)。この端末だけに保存し、
// 入力欄を離れたときか Enter で保存し、保存の通知を出す (#1740)。読めない値は、欄の下に理由を出して保存しない。
export function DataBroadcastZipcodeInput() {
  const { t } = useTranslation();
  const [zipcode, setZipcode] = useDataBroadcastZipcode();
  const deviceSave = useDeviceSave();

  return (
    <InfoField
      name={t('settings.account.dataBroadcastZipcode')}
      info={t('settings.account.dataBroadcastZipcodeHelp')}
    >
      {(id) => (
        <AutoSaveTextInput
          id={id}
          placeholder="1000001"
          inputMode="numeric"
          autoComplete="postal-code"
          value={zipcode}
          validate={(value) =>
            normalizeZipcode(value) === null
              ? t('settings.account.dataBroadcastZipcodeInvalid')
              : null
          }
          normalize={(value) => normalizeZipcode(value) ?? value}
          onSave={(value) => {
            deviceSave(setZipcode)(value);

            return Promise.resolve(true);
          }}
          styles={{ input: { maxWidth: 280 } }}
        />
      )}
    </InfoField>
  );
}
