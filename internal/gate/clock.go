// SPDX-License-Identifier: Apache-2.0

package gate

// Scaled is a site's clock whose owner answers for its scale: it refuses any but the real time for what cannot follow
// another. It is how flightpath's command line gives its clock.
type Scaled interface{ AnswersForScale() }
