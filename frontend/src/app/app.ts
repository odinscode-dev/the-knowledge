import { ChangeDetectionStrategy, Component } from "@angular/core";
import { RouterOutlet } from "@angular/router";
import { NotificationOutlet } from "@odinscode/carbide-ng-core";

@Component({
  selector: "app-root",
  imports: [RouterOutlet, NotificationOutlet],
  template: `<router-outlet /><cng-notifications />`,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class App {}
