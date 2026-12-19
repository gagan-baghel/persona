import { DetachedWindowContent } from '../components/DetachedWindowPage';

@Entry
@ComponentV2
struct DetachedWindowPage {
  build() {
    Column() {
      DetachedWindowContent()
    }
    .width('100%')
    .height('100%')
  }
}
