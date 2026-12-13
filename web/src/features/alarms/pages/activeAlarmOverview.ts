import type {AlarmSeverity} from '../../../shared/presentation/alarmSeverity'

export type ActiveAlarmRow={
  ruleId:string;pointId:string;pointCode:string;pointName:string;pointArchived:boolean
  comparator:string;severity:AlarmSeverity;activationSequence?:string;activatedAt:string;acknowledged:boolean
}
