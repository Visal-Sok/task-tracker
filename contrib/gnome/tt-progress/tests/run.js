// Unit tests for the pure modules in ../lib. Run:
//   gjs -m contrib/gnome/tt-progress/tests/run.js
import System from 'system';
import {runAll} from './harness.js';

import './model_test.js';
import './card_test.js';

System.exit(runAll() ? 1 : 0);
