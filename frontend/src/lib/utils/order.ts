/**
 * The order of questions whose answers may cross. ask is called with each of
 * them, and what it returns once the answer is there: false when a later one
 * was answered before, so that this answer is out of date.
 */
export class Order {
  #asked = 0;
  #answered = 0;

  ask(): () => boolean {
    const n = ++this.#asked;
    return () => {
      if (n < this.#answered) {
        return false;
      }
      this.#answered = n;
      return true;
    };
  }
}
