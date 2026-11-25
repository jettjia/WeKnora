// Business modeling / ontology studio messages, split into the official
// per-domain locale layout so lazy locale loading cannot overwrite them.
import { messages } from "../../../ontology/messages"

const ontology = messages["ko-KR"] ?? messages["zh-CN"]

export default {
  kg: ontology.kg,
}
