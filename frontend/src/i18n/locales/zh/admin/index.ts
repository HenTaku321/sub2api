import overview from './overview'
import reprice from './reprice'
import channels from './channels'
import accounts from './accounts'
import modelEffects from './modelEffects'
import resources from './resources'
import ops from './ops'
import settings from './settings'
import audit from './audit'
import promptAudit from './promptAudit'
import plugins from './plugins'

export default {
  ...overview,
  reprice,
  ...channels,
  ...accounts,
  modelEffects,
  ...resources,
  ...ops,
  ...settings,
  ...audit,
  ...promptAudit,
  ...plugins,
}
